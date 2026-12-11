package fibd

import (
	"context"
	"fmt"
	"math/rand"
	"sync"
	"time"
)

// Scheduler 负责按天规划随机槽位、在时间窗内派发下载、处理失败替补与手动触发。
type Scheduler struct {
	cfg   *Config
	state *State
	dl    *Downloader
	sink  Sink
	rng   *rand.Rand

	wake chan struct{}
	sem  chan struct{}
	done chan struct{}
	wg   sync.WaitGroup

	mu         sync.Mutex
	running    map[string]bool
	plannedDay string
	lastManual time.Time
}

func NewScheduler(cfg *Config, st *State, dl *Downloader, sink Sink) *Scheduler {
	conc := cfg.Download.MaxConcurrent
	if conc < 1 {
		conc = 1
	}
	return &Scheduler{
		cfg:     cfg,
		state:   st,
		dl:      dl,
		sink:    sink,
		rng:     rand.New(rand.NewSource(time.Now().UnixNano())),
		wake:    make(chan struct{}, 1),
		sem:     make(chan struct{}, conc),
		done:    make(chan struct{}),
		running: make(map[string]bool),
	}
}

func (s *Scheduler) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Done 在派发循环退出后关闭。
func (s *Scheduler) Done() <-chan struct{} { return s.done }

// Wait 等待所有下载协程结束。
func (s *Scheduler) Wait() { s.wg.Wait() }

func (s *Scheduler) minGap() time.Duration {
	return time.Duration(s.cfg.Download.MinGapMinutes) * time.Minute
}

func (s *Scheduler) dailyCapBytes() int64 {
	return int64(s.cfg.Download.MaxDailyGB * 1e9)
}

func (s *Scheduler) inWindow(now time.Time) bool {
	start, end := dayWindow(now, s.cfg.Download.ActiveHours)
	return !now.Before(start) && now.Before(end)
}

// Run 是派发主循环，ctx 取消后退出。
func (s *Scheduler) Run(ctx context.Context) {
	defer close(s.done)
	s.ensurePlan(time.Now())
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		now := time.Now()
		s.ensurePlan(now)
		sl, wait, progressed := s.nextSlot(now)
		if progressed {
			continue
		}
		if sl != nil {
			if !s.startSlot(ctx, sl) {
				wait = 2 * time.Second
			} else {
				continue
			}
		}
		if wait > 30*time.Second {
			wait = 30 * time.Second
		}
		if wait < 200*time.Millisecond {
			wait = 200 * time.Millisecond
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		case <-s.wake:
			timer.Stop()
		}
	}
}

// ensurePlan 每天补一次计划；重启后若有今天的 pending 槽位则沿用。
func (s *Scheduler) ensurePlan(now time.Time) {
	key := dayKey(now)
	s.mu.Lock()
	if s.plannedDay == key {
		s.mu.Unlock()
		return
	}
	s.plannedDay = key
	s.mu.Unlock()

	start, _ := dayWindow(now, s.cfg.Download.ActiveHours)
	s.state.SkipPendingBefore(start.Unix(), "跨天未执行")

	if s.state.PendingCountToday() > 0 {
		return
	}
	_, end := dayWindow(now, s.cfg.Download.ActiveHours)
	base := now
	if now.Before(start) {
		base = start
	}
	if !base.Before(end) {
		s.sink("plan", "计划", "当前已过活动时间窗，今天不再安排新槽位")
		return
	}
	count := planCount(s.cfg.Download.DailyFiles, base, start, end, s.minGap())
	slots := buildSlots(base, end, count, s.minGap(), s.rng)
	if len(slots) == 0 {
		s.sink("plan", "计划", "剩余时间不足以安排槽位，今天不再安排")
		return
	}
	planned := make([]*Slot, 0, len(slots))
	for _, ts := range slots {
		planned = append(planned, &Slot{TS: ts, Status: "pending"})
	}
	s.state.ReplaceSlots(base.Unix(), planned)
	s.sink("plan", "计划", fmt.Sprintf("今日计划 %d 个槽位（窗口 %02d:00-%02d:00，最小间隔 %d 分钟）",
		len(planned), s.cfg.Download.ActiveHours[0], s.cfg.Download.ActiveHours[1], s.cfg.Download.MinGapMinutes))
	s.sink("plan", "计划", fmt.Sprintf("首个槽位 %s", time.Unix(planned[0].TS, 0).Format("15:04")))
}

// nextSlot 返回第一个到点的 pending 槽位；progressed 表示刚刚清理了过期槽位。
func (s *Scheduler) nextSlot(now time.Time) (*Slot, time.Duration, bool) {
	grace := time.Duration(s.cfg.Download.SlotGraceMinutes) * time.Minute
	for _, sl := range s.state.PendingSlots() {
		ts := time.Unix(sl.TS, 0)
		if now.After(ts.Add(grace)) {
			s.state.UpdateSlot(sl.TS, func(x *Slot) {
				x.Status = "skipped"
				x.Error = "超过宽限时间未执行"
				x.FinishedTS = now.Unix()
			})
			s.sink("warn", "计划", fmt.Sprintf("跳过过期槽位 %s", ts.Format("15:04")))
			return nil, 0, true
		}
		if !ts.After(now) {
			return sl, 0, false
		}
		return nil, time.Until(ts), false
	}
	return nil, 30 * time.Second, false
}

func (s *Scheduler) pickFor(now time.Time) *FileSpec {
	s.mu.Lock()
	exclude := make(map[string]bool, len(s.running))
	for name := range s.running {
		exclude[name] = true
	}
	s.mu.Unlock()

	cooldown := time.Duration(s.cfg.Download.FileCooldownHours) * time.Hour
	fs := pickFile(s.state.Files(), now, cooldown, exclude, s.rng)
	if fs == nil {
		return nil
	}
	for i := range s.cfg.Files {
		if s.cfg.Files[i].Name == fs.Name {
			return &s.cfg.Files[i]
		}
	}
	return nil
}

// startSlot 尝试派发一个槽位，容量不足时返回 false。
func (s *Scheduler) startSlot(ctx context.Context, sl *Slot) bool {
	select {
	case s.sem <- struct{}{}:
	default:
		return false
	}
	release := func() { <-s.sem }

	if ctx.Err() != nil {
		release()
		return true
	}
	if s.state.TodayBytes() >= s.dailyCapBytes() {
		s.state.UpdateSlot(sl.TS, func(x *Slot) {
			x.Status = "skipped"
			x.Error = "已达到今日流量上限"
			x.FinishedTS = time.Now().Unix()
		})
		s.sink("warn", "计划", "已达到今日流量上限，跳过槽位")
		release()
		return true
	}

	spec := s.pickFor(time.Now())
	if spec == nil {
		s.state.UpdateSlot(sl.TS, func(x *Slot) {
			x.Status = "skipped"
			x.Error = "没有可用文件"
			x.FinishedTS = time.Now().Unix()
		})
		s.sink("warn", "计划", "没有可用文件（全部冷却或禁用），跳过槽位")
		release()
		return true
	}

	s.mu.Lock()
	s.running[spec.Name] = true
	s.mu.Unlock()
	s.state.UpdateSlot(sl.TS, func(x *Slot) {
		x.Status = "running"
		x.File = spec.Name
		x.Attempts = 0
	})

	s.sink("launch", "槽位", fmt.Sprintf("开始下载 %s（%s）", spec.Name, time.Now().Format("15:04:05")))
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer release()
		defer func() {
			s.mu.Lock()
			delete(s.running, spec.Name)
			s.mu.Unlock()
		}()
		started := time.Now()
		res := s.dl.Run(ctx, spec, sl.TS)
		if res.Err != nil {
			errMsg := res.Err.Error()
			if ctx.Err() != nil {
				errMsg = "程序退出中断"
				s.state.UpdateSlot(sl.TS, func(x *Slot) { x.Status = "skipped"; x.Error = errMsg })
			}
			s.sink("error", "槽位", fmt.Sprintf("%s 完成但失败: %s", spec.Name, errMsg))
			if ctx.Err() == nil && s.cfg.Download.substituteOnFailure() {
				s.substitute()
			}
			return
		}
		el := time.Since(started).Seconds()
		speed := float64(res.Bytes) / el
		s.sink("ok", "槽位", fmt.Sprintf("%s 完成 %s，用时 %s，均速 %.1f MB/s",
			spec.Name, fmtBytes(res.Bytes), elDuration(el), speed/1e6))
	}()
	return true
}

func (s *Scheduler) substitute() {
	now := time.Now()
	if !s.inWindow(now) {
		return
	}
	if s.state.TodayFailures() >= int64(s.cfg.Download.DailyFiles) {
		return
	}
	ts := now.Add(s.minGap())
	_, end := dayWindow(now, s.cfg.Download.ActiveHours)
	if !ts.Before(end) {
		return
	}
	sl := &Slot{TS: ts.Unix(), Status: "pending"}
	s.state.AddSlot(sl)
	s.sink("plan", "替补", fmt.Sprintf("失败替补已安排：%s", ts.Format("15:04")))
	s.signal()
}

// Trigger 手动插入一个立即执行的槽位（WebUI / API 触发）。
// force=true 时跳过活动时间窗与今日额度检查，用于临时下行测试。
func (s *Scheduler) Trigger(force bool) (int64, error) {
	if !s.cfg.Web.AllowManualTrigger {
		return 0, fmt.Errorf("手动触发未启用（web.allow_manual_trigger: false）")
	}
	s.mu.Lock()
	if !s.lastManual.IsZero() && time.Since(s.lastManual) < time.Minute {
		left := time.Minute - time.Since(s.lastManual)
		s.mu.Unlock()
		return 0, fmt.Errorf("手动触发太频繁，请 %d 秒后再试", int(left.Seconds())+1)
	}
	s.mu.Unlock()

	now := time.Now()
	if !force {
		if !s.inWindow(now) {
			return 0, fmt.Errorf("当前不在活动时间窗 %02d:00-%02d:00 内",
				s.cfg.Download.ActiveHours[0], s.cfg.Download.ActiveHours[1])
		}
		if s.state.TodayBytes() >= s.dailyCapBytes() {
			return 0, fmt.Errorf("已达到今日流量上限 %.1f GB", s.cfg.Download.MaxDailyGB)
		}
	}
	sl := &Slot{TS: now.Unix(), Status: "pending", Manual: true}
	s.state.AddSlot(sl)

	s.mu.Lock()
	s.lastManual = now
	s.mu.Unlock()
	s.signal()
	if force {
		s.sink("launch", "手动", "已插入强制测试槽位（忽略时间窗与额度）")
	} else {
		s.sink("launch", "手动", "已插入手动下载槽位")
	}
	return sl.TS, nil
}

// ActiveCount 返回正在运行的下载数。
func (s *Scheduler) ActiveCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.running)
}

func elDuration(sec float64) string {
	d := time.Duration(sec * float64(time.Second))
	if d < time.Minute {
		return d.Round(time.Second).String()
	}
	return d.Round(time.Second).String()
}
