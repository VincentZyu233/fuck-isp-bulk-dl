package main

import (
	"math/rand"
	"testing"
	"time"
)

func TestPlanCount(t *testing.T) {
	loc := time.Local
	start := time.Date(2026, 12, 11, 9, 0, 0, 0, loc)
	end := time.Date(2026, 12, 11, 23, 0, 0, 0, loc)

	atStart := planCount(10, start, start, end, 20*time.Minute)
	if atStart != 10 {
		t.Fatalf("窗口开始时应为 10，得到 %d", atStart)
	}
	noon := time.Date(2026, 12, 11, 16, 0, 0, 0, loc)
	if n := planCount(10, noon, start, end, 20*time.Minute); n < 1 || n > 10 {
		t.Fatalf("窗口中段数量越界: %d", n)
	}
	if n := planCount(10, end, start, end, 20*time.Minute); n != 0 {
		t.Fatalf("窗口结束后应为 0，得到 %d", n)
	}
	nearEnd := end.Add(-10 * time.Minute)
	if n := planCount(10, nearEnd, start, end, 20*time.Minute); n != 0 {
		t.Fatalf("临近结束应放弃，得到 %d", n)
	}
}

func TestBuildSlotsSpacing(t *testing.T) {
	loc := time.Local
	start := time.Date(2026, 12, 11, 9, 0, 0, 0, loc)
	end := time.Date(2026, 12, 11, 21, 0, 0, 0, loc)
	minGap := 20 * time.Minute
	rng := rand.New(rand.NewSource(42))

	slots := buildSlots(start, end, 5, minGap, rng)
	if len(slots) != 5 {
		t.Fatalf("期望 5 个槽位，得到 %d", len(slots))
	}
	var prev time.Time
	for i, ts := range slots {
		cur := time.Unix(ts, 0)
		if cur.Before(start) || !cur.Before(end) {
			t.Fatalf("槽位 %d 越界: %s", i, cur)
		}
		if i > 0 && cur.Sub(prev) < minGap {
			t.Fatalf("槽位间隔不足: %s -> %s", prev, cur)
		}
		prev = cur
	}
}

func TestBuildSlotsTooShort(t *testing.T) {
	start := time.Now()
	end := start.Add(10 * time.Minute)
	rng := rand.New(rand.NewSource(1))
	if slots := buildSlots(start, end, 3, 20*time.Minute, rng); slots != nil {
		t.Fatalf("窗口过短应返回 nil，得到 %v", slots)
	}
}

func TestPickFileCooldown(t *testing.T) {
	now := time.Now()
	cooldown := 24 * time.Hour
	files := []*FileState{
		{Name: "recent", Enabled: true, LastUsedTS: now.Add(-time.Hour).Unix()},
		{Name: "cold", Enabled: true, LastUsedTS: now.Add(-100 * time.Hour).Unix()},
		{Name: "disabled", Enabled: false, LastUsedTS: 0},
	}
	rng := rand.New(rand.NewSource(7))
	for i := 0; i < 10; i++ {
		f := pickFile(files, now, cooldown, nil, rng)
		if f == nil || f.Name != "cold" {
			t.Fatalf("应优先选择冷却期外的文件，得到 %+v", f)
		}
	}
}
