package main

import (
	"math"
	"math/rand"
	"sort"
	"time"
)

const dayFmt = "2006-01-02"

func dayKey(t time.Time) string {
	return t.Local().Format(dayFmt)
}

// dayWindow 返回本地时区下某天的活动窗口 [start, end)。
func dayWindow(t time.Time, hours []int) (time.Time, time.Time) {
	y, m, d := t.Local().Date()
	loc := t.Location()
	start := time.Date(y, m, d, hours[0], 0, 0, 0, loc)
	end := time.Date(y, m, d, hours[1], 0, 0, 0, loc)
	return start, end
}

// planCount 按剩余窗口比例计算今天还要补多少个槽，至少 1 个。
func planCount(daily int, now, start, end time.Time, minGap time.Duration) int {
	if !now.Before(end) {
		return 0
	}
	avail := end.Sub(now)
	if avail < 2*minGap {
		return 0
	}
	total := end.Sub(start)
	if total <= 0 {
		return 0
	}
	n := int(math.Round(float64(daily) * avail.Seconds() / total.Seconds()))
	if n < 1 {
		n = 1
	}
	if n > daily {
		n = daily
	}
	return n
}

// buildSlots 用分层抽样在 [start, end) 内生成 count 个随机槽位，并保证相邻间隔 >= minGap。
func buildSlots(start, end time.Time, count int, minGap time.Duration, rng *rand.Rand) []int64 {
	if count <= 0 || !start.Before(end) {
		return nil
	}
	span := end.Sub(start)
	if span < time.Duration(float64(minGap)*1.2) {
		return nil
	}
	width := span / time.Duration(count)
	if width <= 0 {
		return nil
	}
	picks := make([]time.Time, 0, count)
	for i := 0; i < count; i++ {
		lo := start.Add(time.Duration(i) * width)
		hi := lo.Add(width)
		spanN := int64(hi.Sub(lo))
		if spanN <= 0 {
			picks = append(picks, lo)
			continue
		}
		picks = append(picks, lo.Add(time.Duration(rng.Int63n(spanN))))
	}
	sort.Slice(picks, func(i, j int) bool { return picks[i].Before(picks[j]) })
	out := make([]int64, 0, len(picks))
	var last time.Time
	for _, p := range picks {
		if !last.IsZero() && p.Before(last.Add(minGap)) {
			p = last.Add(minGap)
		}
		if p.After(end) {
			continue
		}
		out = append(out, p.Unix())
		last = p
	}
	return out
}

// pickFile 在文件池里按 LRU + 随机选择：优先冷却期外、最久未用的那一半。
func pickFile(files []*FileState, now time.Time, cooldown time.Duration, exclude map[string]bool, rng *rand.Rand) *FileState {
	pool := make([]*FileState, 0, len(files))
	for _, f := range files {
		if f == nil || !f.Enabled || exclude[f.Name] {
			continue
		}
		if f.DisabledUntilTS > now.Unix() {
			continue
		}
		pool = append(pool, f)
	}
	if len(pool) == 0 {
		return nil
	}
	fresh := make([]*FileState, 0, len(pool))
	for _, f := range pool {
		if now.Unix()-f.LastUsedTS >= int64(cooldown.Seconds()) {
			fresh = append(fresh, f)
		}
	}
	cands := fresh
	if len(cands) == 0 {
		cands = pool
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].LastUsedTS < cands[j].LastUsedTS })
	k := (len(cands) + 1) / 2
	return cands[rng.Intn(k)]
}
