package fibd

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

type FileState struct {
	Name            string `json:"name"`
	Enabled         bool   `json:"enabled"`
	LastUsedTS      int64  `json:"last_used_ts"`
	SuccessCount    int64  `json:"success_count"`
	FailCount       int64  `json:"fail_count"`
	DisabledUntilTS int64  `json:"disabled_until_ts"`
	BytesTotal      int64  `json:"bytes_total"`
}

type Slot struct {
	TS         int64  `json:"ts"`
	Status     string `json:"status"`
	File       string `json:"file"`
	Attempts   int    `json:"attempts"`
	Bytes      int64  `json:"bytes"`
	Error      string `json:"error,omitempty"`
	FinishedTS int64  `json:"finished_ts,omitempty"`
	Manual     bool   `json:"manual,omitempty"`
}

type DayUsage struct {
	Date     string `json:"date"`
	Files    int    `json:"files"`
	Bytes    int64  `json:"bytes"`
	Attempts int    `json:"attempts"`
	Failures int    `json:"failures"`
}

type HourUsage struct {
	TS    int64 `json:"ts"`
	Bytes int64 `json:"bytes"`
}

type TrafficPoint struct {
	TS    int64 `json:"ts"`
	Bytes int64 `json:"bytes"`
}

type Event struct {
	TS    int64  `json:"ts"`
	Level string `json:"level"`
	Tag   string `json:"tag"`
	Msg   string `json:"msg"`
}

type persistedState struct {
	Files []*FileState `json:"files"`
	Slots []*Slot      `json:"slots"`
	Days  []*DayUsage  `json:"days"`
	Hours []*HourUsage `json:"hours,omitempty"`
}

// State 管理 data/state.json 与 data/events.jsonl 的读写。
type State struct {
	mu       sync.Mutex
	path     string
	eventDir string
	files    map[string]*FileState
	order    []string
	slots    []*Slot
	days     map[string]*DayUsage
	hours    map[int64]int64
	saveCh   chan struct{}
	stopCh   chan struct{}
	doneCh   chan struct{}
}

func LoadState(cfg *Config) (*State, error) {
	s := &State{
		path:     cfg.Storage.StatePath,
		eventDir: filepath.Dir(cfg.Storage.StatePath),
		files:    make(map[string]*FileState),
		days:     make(map[string]*DayUsage),
		hours:    make(map[int64]int64),
		saveCh:   make(chan struct{}, 1),
		stopCh:   make(chan struct{}),
		doneCh:   make(chan struct{}),
	}
	for _, spec := range cfg.Files {
		s.files[spec.Name] = &FileState{Name: spec.Name, Enabled: true}
		s.order = append(s.order, spec.Name)
	}
	if data, err := os.ReadFile(s.path); err == nil {
		var ps persistedState
		if err := json.Unmarshal(data, &ps); err != nil {
			return nil, fmt.Errorf("解析状态文件失败 %s: %w", s.path, err)
		}
		for _, f := range ps.Files {
			if cur, ok := s.files[f.Name]; ok {
				cur.LastUsedTS = f.LastUsedTS
				cur.SuccessCount = f.SuccessCount
				cur.FailCount = f.FailCount
				cur.DisabledUntilTS = f.DisabledUntilTS
				cur.BytesTotal = f.BytesTotal
			}
		}
		s.slots = ps.Slots
		for _, d := range ps.Days {
			s.days[d.Date] = d
		}
		for _, h := range ps.Hours {
			if h != nil {
				s.hours[h.TS] += h.Bytes
			}
		}
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("读取状态文件失败 %s: %w", s.path, err)
	}
	if len(s.hours) == 0 {
		s.backfillHoursLocked()
	}
	s.pruneLocked(cfg.Storage.MaxAgeDays)
	return s, nil
}

func (s *State) Start() {
	go s.saveLoop()
}

func (s *State) Stop() {
	select {
	case <-s.stopCh:
		return
	default:
	}
	close(s.stopCh)
	<-s.doneCh
}

func (s *State) requestSave() {
	select {
	case s.saveCh <- struct{}{}:
	default:
	}
}

func (s *State) saveLoop() {
	defer close(s.doneCh)
	for {
		select {
		case <-s.stopCh:
			if err := s.save(); err != nil {
				errorLog("state", "退出保存失败: "+err.Error())
			}
			return
		case <-s.saveCh:
			// 合并短时间内的多次变更，最多每 2 秒落盘一次。
			t := time.NewTimer(2 * time.Second)
			select {
			case <-t.C:
			case <-s.stopCh:
				t.Stop()
				if err := s.save(); err != nil {
					errorLog("state", "退出保存失败: "+err.Error())
				}
				return
			}
			if err := s.save(); err != nil {
				errorLog("state", "保存失败: "+err.Error())
			}
		}
	}
}

func (s *State) save() error {
	s.mu.Lock()
	ps := persistedState{Files: s.snapshotFilesLocked(), Slots: append([]*Slot(nil), s.slots...), Days: s.snapshotDaysLocked(), Hours: s.snapshotHoursLocked()}
	s.mu.Unlock()

	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(ps, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func (s *State) snapshotFilesLocked() []*FileState {
	out := make([]*FileState, 0, len(s.order))
	for _, name := range s.order {
		cp := *s.files[name]
		out = append(out, &cp)
	}
	return out
}

func (s *State) snapshotDaysLocked() []*DayUsage {
	out := make([]*DayUsage, 0, len(s.days))
	for _, d := range s.days {
		cp := *d
		out = append(out, &cp)
	}
	return out
}

func (s *State) snapshotHoursLocked() []*HourUsage {
	out := make([]*HourUsage, 0, len(s.hours))
	for ts, b := range s.hours {
		out = append(out, &HourUsage{TS: ts, Bytes: b})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TS < out[j].TS })
	return out
}

// backfillHoursLocked 在首次升级到带小时分桶的版本时，用历史槽位近似还原小时流量。
func (s *State) backfillHoursLocked() {
	for _, sl := range s.slots {
		if sl == nil || sl.Bytes <= 0 {
			continue
		}
		ts := sl.FinishedTS
		if ts == 0 {
			ts = sl.TS
		}
		s.hours[hourStart(time.Unix(ts, 0))] += sl.Bytes
	}
}

func (s *State) pruneLocked(maxAgeDays int) {
	if maxAgeDays <= 0 {
		maxAgeDays = 180
	}
	cutoff := dayKey(time.Now().AddDate(0, 0, -maxAgeDays))
	for k := range s.days {
		if k < cutoff {
			delete(s.days, k)
		}
	}
	cutTS := time.Now().AddDate(0, 0, -maxAgeDays).Unix()
	kept := s.slots[:0]
	for _, sl := range s.slots {
		if sl.TS >= cutTS {
			kept = append(kept, sl)
		}
	}
	s.slots = kept
	// 小时分桶固定保留 35 天，覆盖 30 天趋势图。
	hourCut := time.Now().AddDate(0, 0, -35).Unix()
	for ts := range s.hours {
		if ts < hourCut {
			delete(s.hours, ts)
		}
	}
}

// Files 返回按配置顺序排列的文件状态副本。
func (s *State) Files() []*FileState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshotFilesLocked()
}

// SlotsSince 返回 ts >= since 的槽位副本。
func (s *State) SlotsSince(since int64) []*Slot {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*Slot, 0, len(s.slots))
	for _, sl := range s.slots {
		if sl.TS >= since {
			cp := *sl
			out = append(out, &cp)
		}
	}
	return out
}

// RecentSlots 返回最近 n 个槽位（按时间正序）。
func (s *State) RecentSlots(n int) []*Slot {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n <= 0 || n > len(s.slots) {
		n = len(s.slots)
	}
	out := make([]*Slot, 0, n)
	for _, sl := range s.slots[len(s.slots)-n:] {
		cp := *sl
		out = append(out, &cp)
	}
	return out
}

// ReplaceSlots 用新的规划结果替换 now 之后仍为 pending 的槽位。
func (s *State) ReplaceSlots(now int64, slots []*Slot) {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := make([]*Slot, 0, len(s.slots)+len(slots))
	for _, sl := range s.slots {
		if sl.TS >= now && sl.Status == "pending" {
			continue
		}
		kept = append(kept, sl)
	}
	for _, sl := range slots {
		sl.TS = s.uniqueTSLocked(sl.TS, kept)
		kept = append(kept, sl)
	}
	sortSlots(kept)
	s.slots = kept
	s.pruneLocked(0)
	s.requestSave()
}

func (s *State) uniqueTSLocked(ts int64, extra []*Slot) int64 {
	for {
		used := false
		for _, sl := range s.slots {
			if sl.TS == ts {
				used = true
				break
			}
		}
		if !used {
			for _, sl := range extra {
				if sl.TS == ts {
					used = true
					break
				}
			}
		}
		if !used {
			return ts
		}
		ts++
	}
}

func sortSlots(slots []*Slot) {
	for i := 1; i < len(slots); i++ {
		for j := i; j > 0 && slots[j].TS < slots[j-1].TS; j-- {
			slots[j], slots[j-1] = slots[j-1], slots[j]
		}
	}
}

// UpdateSlot 按 TS 找到槽位并更新。
func (s *State) UpdateSlot(ts int64, fn func(*Slot)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sl := range s.slots {
		if sl.TS == ts {
			fn(sl)
			s.requestSave()
			return
		}
	}
}

// AddSlot 插入一个临时槽位（手动触发 / 失败替补）。
func (s *State) AddSlot(sl *Slot) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sl.TS = s.uniqueTSLocked(sl.TS, nil)
	s.slots = append(s.slots, sl)
	sortSlots(s.slots)
	s.pruneLocked(0)
	s.requestSave()
}

// Usage 返回今天与近 n 天的用量。
func (s *State) Usage(days int) (today *DayUsage, recent []*DayUsage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.days[dayKey(time.Now())]
	if d == nil {
		d = &DayUsage{Date: dayKey(time.Now())}
	}
	cp := *d
	today = &cp
	if days <= 0 {
		days = 14
	}
	recent = make([]*DayUsage, 0, days)
	for i := days - 1; i >= 0; i-- {
		k := dayKey(time.Now().AddDate(0, 0, -i))
		if v := s.days[k]; v != nil {
			c := *v
			recent = append(recent, &c)
		} else {
			recent = append(recent, &DayUsage{Date: k})
		}
	}
	return today, recent
}

func (s *State) dayLocked() *DayUsage {
	k := dayKey(time.Now())
	d := s.days[k]
	if d == nil {
		d = &DayUsage{Date: k}
		s.days[k] = d
	}
	return d
}

// RecordAttempt 记录一次尝试，返回今天已尝试的次数（含本次）。
func (s *State) RecordAttempt(name string) (attemptsToday int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if f := s.files[name]; f != nil {
		f.LastUsedTS = time.Now().Unix()
	}
	d := s.dayLocked()
	d.Attempts++
	s.requestSave()
	return int64(d.Attempts)
}

func (s *State) RecordBytes(name string, n int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if f := s.files[name]; f != nil {
		f.BytesTotal += n
	}
	s.dayLocked().Bytes += n
	if n > 0 {
		s.hours[hourStart(time.Now())] += n
	}
	s.requestSave()
}

func (s *State) RecordSuccess(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if f := s.files[name]; f != nil {
		f.SuccessCount++
	}
	s.dayLocked().Files++
	s.requestSave()
}

func (s *State) RecordFailure(name string, disableFor time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if f := s.files[name]; f != nil {
		f.FailCount++
		if disableFor > 0 {
			f.DisabledUntilTS = time.Now().Add(disableFor).Unix()
		}
	}
	s.dayLocked().Failures++
	s.requestSave()
}

// TodayAttempts 返回今天已发起的下载尝试数。
func (s *State) TodayAttempts() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.days[dayKey(time.Now())]
	if d == nil {
		return 0
	}
	return int64(d.Attempts)
}

func (s *State) TodayBytes() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.days[dayKey(time.Now())]
	if d == nil {
		return 0
	}
	return d.Bytes
}

// Traffic 返回 [from, to] 区间的流量分桶，byDay=true 时按本地自然日聚合。
func (s *State) Traffic(from, to int64, byDay bool) []TrafficPoint {
	s.mu.Lock()
	defer s.mu.Unlock()
	buckets := make(map[int64]int64)
	for ts, b := range s.hours {
		if ts < from || ts > to {
			continue
		}
		k := ts
		if byDay {
			k = localDayStart(time.Unix(ts, 0))
		}
		buckets[k] += b
	}
	out := make([]TrafficPoint, 0, 32)
	if byDay {
		t := time.Unix(localDayStart(time.Unix(from, 0)), 0)
		end := time.Unix(localDayStart(time.Unix(to, 0)), 0)
		for !t.After(end) {
			out = append(out, TrafficPoint{TS: t.Unix(), Bytes: buckets[t.Unix()]})
			t = t.AddDate(0, 0, 1)
		}
		return out
	}
	t := time.Unix(hourStart(time.Unix(from, 0)), 0)
	for t.Unix() <= to {
		out = append(out, TrafficPoint{TS: t.Unix(), Bytes: buckets[t.Unix()]})
		t = t.Add(time.Hour)
	}
	return out
}

func hourStart(t time.Time) int64 {
	lt := t.Local()
	return time.Date(lt.Year(), lt.Month(), lt.Day(), lt.Hour(), 0, 0, 0, lt.Location()).Unix()
}

func localDayStart(t time.Time) int64 {
	lt := t.Local()
	return time.Date(lt.Year(), lt.Month(), lt.Day(), 0, 0, 0, 0, lt.Location()).Unix()
}

func (s *State) TodayFailures() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.days[dayKey(time.Now())]
	if d == nil {
		return 0
	}
	return int64(d.Failures)
}

// PendingSlots 返回状态为 pending 的槽位副本，按时间正序。
func (s *State) PendingSlots() []*Slot {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*Slot, 0, len(s.slots))
	for _, sl := range s.slots {
		if sl.Status == "pending" {
			cp := *sl
			out = append(out, &cp)
		}
	}
	return out
}

// PendingCountToday 返回今天剩余 pending 槽位数量。
func (s *State) PendingCountToday() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := dayKey(time.Now())
	n := 0
	for _, sl := range s.slots {
		if sl.Status == "pending" && dayKey(time.Unix(sl.TS, 0)) == key {
			n++
		}
	}
	return n
}

// SkipPendingBefore 把早于 ts 的 pending 槽位标记为 skipped。
func (s *State) SkipPendingBefore(ts int64, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	now := time.Now().Unix()
	for _, sl := range s.slots {
		if sl.Status == "pending" && sl.TS < ts {
			sl.Status = "skipped"
			sl.Error = reason
			sl.FinishedTS = now
			changed = true
		}
	}
	if changed {
		s.requestSave()
	}
}

func (s *State) eventPath() string {
	return filepath.Join(s.eventDir, "events.jsonl")
}

// AppendEvent 追加事件到 NDJSON 日志文件（调用方已加锁时用 locked 版本）。
func (s *State) AppendEvent(ev Event) {
	if err := os.MkdirAll(s.eventDir, 0o755); err != nil {
		return
	}
	f, err := os.OpenFile(s.eventPath(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	b, err := json.Marshal(ev)
	if err != nil {
		return
	}
	f.Write(append(b, '\n'))
}

// RecentEvents 从事件文件尾部读取最近 limit 条。
func (s *State) RecentEvents(limit int) []Event {
	if limit <= 0 {
		limit = 500
	}
	f, err := os.Open(s.eventPath())
	if err != nil {
		return nil
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 256*1024)
	ring := make([]Event, 0, limit)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var ev Event
		if err := json.Unmarshal(line, &ev); err != nil {
			continue
		}
		if len(ring) == limit {
			copy(ring, ring[1:])
			ring[limit-1] = ev
		} else {
			ring = append(ring, ev)
		}
	}
	return ring
}

// TrimEvents 按大小上限和保留天数裁剪事件日志（保留尾部）。
func (s *State) TrimEvents(maxBytes int64, maxAgeDays int) {
	path := s.eventPath()
	fi, err := os.Stat(path)
	if err != nil || fi.Size() == 0 {
		return
	}
	if maxBytes <= 0 {
		maxBytes = 32 << 20
	}
	if maxAgeDays <= 0 {
		maxAgeDays = 180
	}
	sizeTrim := fi.Size() > maxBytes
	cutoff := time.Now().AddDate(0, 0, -maxAgeDays).Unix()

	all := s.RecentEvents(1 << 20)
	filtered := all[:0]
	removedByAge := false
	for _, ev := range all {
		if ev.TS < cutoff {
			removedByAge = true
			continue
		}
		filtered = append(filtered, ev)
	}
	if !sizeTrim && !removedByAge {
		return
	}

	var total int64
	start := len(filtered)
	for start > 0 {
		b, err := json.Marshal(filtered[start-1])
		if err != nil {
			start--
			continue
		}
		n := int64(len(b)) + 1
		if total+n > maxBytes {
			break
		}
		total += n
		start--
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	w := bufio.NewWriter(f)
	for _, ev := range filtered[start:] {
		b, err := json.Marshal(ev)
		if err != nil {
			continue
		}
		w.Write(b)
		w.WriteByte('\n')
	}
	w.Flush()
	f.Close()
	os.Rename(tmp, path)
}
