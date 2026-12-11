package fibd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Sink 接收日志事件：同时输出到终端、事件文件和 WebUI 流。
type Sink func(level, tag, msg string)

type DownloadResult struct {
	Bytes    int64
	Attempts int
	Err      error
}

type httpStatusError struct {
	Code       int
	RetryAfter time.Duration
}

func (e *httpStatusError) Error() string {
	if e.RetryAfter > 0 {
		return fmt.Sprintf("HTTP %d（Retry-After %.0fs）", e.Code, e.RetryAfter.Seconds())
	}
	return fmt.Sprintf("HTTP %d", e.Code)
}

type throttler struct {
	mu     sync.Mutex
	rate   float64 // bytes/sec，0 表示不限速
	tokens float64
	burst  float64
	last   time.Time
}

func newThrottler(mbps float64) *throttler {
	if mbps <= 0 {
		return &throttler{}
	}
	rate := mbps * 125000 // Mbps -> bytes/sec
	burst := rate
	if burst < 1<<20 {
		burst = 1 << 20
	}
	return &throttler{rate: rate, burst: burst}
}

func (t *throttler) wait(ctx context.Context, n int) error {
	if t.rate <= 0 {
		return nil
	}
	t.mu.Lock()
	if t.last.IsZero() {
		t.last = time.Now()
		t.tokens = t.burst
	}
	now := time.Now()
	t.tokens += now.Sub(t.last).Seconds() * t.rate
	if t.tokens > t.burst {
		t.tokens = t.burst
	}
	t.last = now
	t.tokens -= float64(n)
	wait := time.Duration(0)
	if t.tokens < 0 {
		wait = time.Duration(-t.tokens / t.rate * float64(time.Second))
	}
	t.mu.Unlock()
	if wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

type Downloader struct {
	cfg      *Config
	state    *State
	sink     Sink
	client   *http.Client
	throttle *throttler
	rng      *rand.Rand
	rngMu    sync.Mutex
}

func NewDownloader(cfg *Config, st *State, sink Sink) *Downloader {
	d := &cfg.Download
	transport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   time.Duration(d.ConnectTimeoutS) * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout:   time.Duration(d.ConnectTimeoutS) * time.Second,
		ResponseHeaderTimeout: time.Duration(d.ReadTimeoutS) * time.Second,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          8,
		MaxIdleConnsPerHost:   2,
		IdleConnTimeout:       90 * time.Second,
	}
	return &Downloader{
		cfg:      cfg,
		state:    st,
		sink:     sink,
		client:   &http.Client{Transport: transport},
		throttle: newThrottler(cfg.Download.SpeedLimitMbps),
		rng:      rand.New(rand.NewSource(time.Now().UnixNano())),
	}
}

func (d *Downloader) randFloat() float64 {
	d.rngMu.Lock()
	defer d.rngMu.Unlock()
	return d.rng.Float64()
}

// Run 下载一个文件（含重试与退避），全部字节被丢弃，不落盘。
func (d *Downloader) Run(parent context.Context, spec *FileSpec, slotTS int64) DownloadResult {
	ctx, cancel := context.WithTimeout(parent, time.Duration(d.cfg.Download.TotalTimeoutS)*time.Second)
	defer cancel()

	var total int64
	var attempts int
	var lastErr error
	maxAttempts := d.cfg.Download.MaxAttempts

	d.state.UpdateSlot(slotTS, func(s *Slot) {
		s.File = spec.Name
		s.Status = "running"
	})

	for attempts < maxAttempts {
		if parent.Err() != nil {
			lastErr = parent.Err()
			break
		}
		attempts++
		d.state.RecordAttempt(spec.Name)
		d.state.UpdateSlot(slotTS, func(s *Slot) {
			s.Attempts = attempts
			s.Status = "running"
			s.Bytes = total
		})

		n, err := d.fetch(ctx, spec, slotTS, total)
		total += n
		if n > 0 {
			d.state.UpdateSlot(slotTS, func(s *Slot) { s.Bytes = total })
		}
		if err == nil && total > 0 {
			d.state.RecordSuccess(spec.Name)
			d.state.UpdateSlot(slotTS, func(s *Slot) {
				s.Status = "done"
				s.FinishedTS = time.Now().Unix()
				s.Error = ""
			})
			return DownloadResult{Bytes: total, Attempts: attempts}
		}
		if err == nil {
			err = errors.New("服务器返回空响应")
		}
		if parent.Err() != nil || (ctx.Err() != nil && errors.Is(err, context.DeadlineExceeded)) {
			lastErr = err
			break
		}
		lastErr = err
		d.sink("warn", "下载", fmt.Sprintf("%s 第 %d/%d 次失败: %v", spec.Name, attempts, maxAttempts, err))

		delay := d.backoff(attempts)
		var se *httpStatusError
		if errors.As(err, &se) && se.RetryAfter > 0 {
			delay = se.RetryAfter
		}
		d.sink("info", "重试", fmt.Sprintf("%s 将在 %s 后重试", spec.Name, delay.Round(time.Second)))
		timer := time.NewTimer(delay)
		select {
		case <-timer.C:
		case <-parent.Done():
			timer.Stop()
			lastErr = parent.Err()
			goto finished
		}
	}
finished:
	disable := time.Duration(d.cfg.Download.FileCooldownHours) * time.Hour / 2
	d.state.RecordFailure(spec.Name, disable)
	msg := "未知错误"
	if lastErr != nil {
		msg = lastErr.Error()
	}
	if total > 0 {
		msg = fmt.Sprintf("%s（已下载 %s）", msg, fmtBytes(total))
	}
	d.state.UpdateSlot(slotTS, func(s *Slot) {
		s.Status = "failed"
		s.Error = msg
		s.FinishedTS = time.Now().Unix()
	})
	return DownloadResult{Bytes: total, Attempts: attempts, Err: lastErr}
}

func (d *Downloader) backoff(attempt int) time.Duration {
	base := time.Duration(d.cfg.Download.BackoffBaseS) * time.Second
	maxD := time.Duration(d.cfg.Download.BackoffMaxS) * time.Second
	dly := base
	for i := 1; i < attempt && dly < maxD; i++ {
		dly *= 2
	}
	if dly > maxD {
		dly = maxD
	}
	jitter := time.Duration(d.randFloat() * float64(dly) * 0.3)
	return dly + jitter
}

func (d *Downloader) newRequest(ctx context.Context, url string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", d.cfg.Download.UserAgent)
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Encoding", "identity")
	return req, nil
}

// discoverSize 用 Range: bytes=0-0 探测远端文件总大小。
func (d *Downloader) discoverSize(ctx context.Context, spec *FileSpec) (int64, error) {
	req, err := d.newRequest(ctx, spec.URL)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Range", "bytes=0-0")
	resp, err := d.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	switch resp.StatusCode {
	case http.StatusPartialContent:
		if total := parseContentRangeTotal(resp.Header.Get("Content-Range")); total > 0 {
			return total, nil
		}
		return 0, errors.New("缺少 Content-Range 总大小")
	case http.StatusOK:
		if resp.ContentLength > 0 {
			return resp.ContentLength, nil
		}
		return 0, errors.New("HEAD/Range 不受支持")
	case http.StatusTooManyRequests:
		return 0, &httpStatusError{Code: resp.StatusCode, RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After"))}
	default:
		return 0, &httpStatusError{Code: resp.StatusCode}
	}
}

func (d *Downloader) fetch(ctx context.Context, spec *FileSpec, slotTS int64, already int64) (int64, error) {
	rangeBytes := int64(spec.RangeGB * 1e9)
	if rangeBytes <= 0 {
		rangeBytes = int64(1.5e9)
	}
	if spec.Mode == "range" {
		total, err := d.discoverSize(ctx, spec)
		if err == nil && total > 0 {
			return d.fetchRange(ctx, spec, slotTS, already, total, rangeBytes)
		}
		if err != nil {
			d.sink("warn", "下载", fmt.Sprintf("%s 探测大小失败，回退整文件模式: %v", spec.Name, err))
		}
	}
	return d.fetchFull(ctx, spec, slotTS, already)
}

func (d *Downloader) fetchFull(ctx context.Context, spec *FileSpec, slotTS int64, already int64) (int64, error) {
	limit := int64(d.cfg.Download.MaxFileGB * 1e9)
	if limit <= 0 {
		limit = int64(6e9)
	}
	req, err := d.newRequest(ctx, spec.URL)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=0-%d", limit-1))
	resp, err := d.client.Do(req)
	if err != nil {
		return 0, err
	}
	if err := checkStatus(resp); err != nil {
		resp.Body.Close()
		return 0, err
	}
	d.sink("download", "下载", fmt.Sprintf("开始 %s（整文件，上限 %s）", spec.Name, fmtBytes(limit)))
	return d.consume(ctx, resp, spec, slotTS, already, limit)
}

func (d *Downloader) fetchRange(ctx context.Context, spec *FileSpec, slotTS int64, already, total, rangeBytes int64) (int64, error) {
	if rangeBytes > total {
		rangeBytes = total
	}
	maxStart := total - rangeBytes
	start := int64(0)
	if maxStart > 0 {
		start = int64(d.randFloat() * float64(maxStart))
	}
	end := start + rangeBytes - 1
	req, err := d.newRequest(ctx, spec.URL)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))
	resp, err := d.client.Do(req)
	if err != nil {
		return 0, err
	}
	if err := checkStatus(resp); err != nil {
		resp.Body.Close()
		return 0, err
	}
	d.sink("download", "下载", fmt.Sprintf("开始 %s（分片 %s~%s / 共 %s）",
		spec.Name, fmtBytes(start), fmtBytes(end+1), fmtBytes(total)))
	return d.consume(ctx, resp, spec, slotTS, already, rangeBytes)
}

func (d *Downloader) consume(ctx context.Context, resp *http.Response, spec *FileSpec, slotTS int64, already, limit int64) (int64, error) {
	defer resp.Body.Close()
	body := io.Reader(resp.Body)
	if limit > 0 {
		body = io.LimitReader(resp.Body, limit)
	}
	buf := make([]byte, 128*1024)
	interval := time.Duration(d.cfg.Download.ProgressLogSeconds) * time.Second
	lastLog := time.Now()
	lastBytes := int64(0)
	var n, recorded int64
	// 流式累加今日流量，页面在下载过程中即可看到实时增长
	defer func() {
		if n > recorded {
			d.state.RecordBytes(spec.Name, n-recorded)
		}
	}()
	for {
		if err := ctx.Err(); err != nil {
			return n, err
		}
		nr, er := body.Read(buf)
		if nr > 0 {
			if werr := d.throttle.wait(ctx, nr); werr != nil {
				return n, werr
			}
			n += int64(nr)
			if time.Since(lastLog) >= interval {
				el := time.Since(lastLog).Seconds()
				speed := float64(n-lastBytes) / el
				d.sink("stats", "进度", fmt.Sprintf("%s %s  %.1f MB/s",
					spec.Name, fmtBytes(n), speed/1e6))
				d.state.UpdateSlot(slotTS, func(s *Slot) { s.Bytes = already + n })
				if delta := n - recorded; delta > 0 {
					d.state.RecordBytes(spec.Name, delta)
					recorded = n
				}
				lastLog = time.Now()
				lastBytes = n
			}
		}
		if er == io.EOF {
			break
		}
		if er != nil {
			return n, er
		}
	}
	if n == 0 {
		return 0, errors.New("服务器返回空响应")
	}
	return n, nil
}

func checkStatus(resp *http.Response) error {
	switch resp.StatusCode {
	case http.StatusOK, http.StatusPartialContent:
		return nil
	case http.StatusTooManyRequests:
		return &httpStatusError{Code: resp.StatusCode, RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After"))}
	default:
		return &httpStatusError{Code: resp.StatusCode}
	}
}

func parseRetryAfter(v string) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	if secs, err := strconv.Atoi(v); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}

func parseContentRangeTotal(v string) int64 {
	// 形如 "bytes 0-0/3945441440"
	idx := strings.LastIndex(v, "/")
	if idx < 0 {
		return 0
	}
	total, err := strconv.ParseInt(strings.TrimSpace(v[idx+1:]), 10, 64)
	if err != nil {
		return 0
	}
	return total
}

func fmtBytes(n int64) string {
	const gb = 1e9
	const mb = 1e6
	const kb = 1e3
	switch {
	case n >= gb:
		return fmt.Sprintf("%.2f GB", float64(n)/gb)
	case n >= mb:
		return fmt.Sprintf("%.1f MB", float64(n)/mb)
	case n >= kb:
		return fmt.Sprintf("%.1f KB", float64(n)/kb)
	default:
		return fmt.Sprintf("%d B", n)
	}
}
