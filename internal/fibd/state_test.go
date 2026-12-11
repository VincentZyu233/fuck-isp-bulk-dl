package fibd

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func testConfig(t *testing.T) *Config {
	t.Helper()
	dir := t.TempDir()
	return &Config{
		Files: []FileSpec{
			{Name: "a", URL: "https://example.com/a", Mode: "full"},
			{Name: "b", URL: "https://example.com/b", Mode: "range"},
		},
		Storage: StorageConfig{
			StatePath:  filepath.Join(dir, "data", "state.json"),
			MaxDiskMB:  32,
			MaxAgeDays: 180,
		},
	}
}

func TestStateRoundtrip(t *testing.T) {
	cfg := testConfig(t)
	st, err := LoadState(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Files()) != 2 {
		t.Fatalf("文件数 = %d", len(st.Files()))
	}
	st.RecordAttempt("a")
	st.RecordBytes("a", 12345)
	st.RecordSuccess("a")
	if err := st.save(); err != nil {
		t.Fatal(err)
	}

	st2, err := LoadState(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var a *FileState
	for _, f := range st2.Files() {
		if f.Name == "a" {
			a = f
		}
	}
	if a == nil {
		t.Fatal("缺少文件 a")
	}
	if a.BytesTotal != 12345 || a.SuccessCount != 1 || a.LastUsedTS == 0 {
		t.Fatalf("状态未正确持久化: %+v", a)
	}
	if got := st2.TodayBytes(); got != 12345 {
		t.Fatalf("TodayBytes = %d", got)
	}
}

func TestSlotsLifecycle(t *testing.T) {
	cfg := testConfig(t)
	st, err := LoadState(cfg)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	sl := &Slot{TS: now, Status: "pending", Manual: true}
	st.AddSlot(sl)
	if n := len(st.PendingSlots()); n != 1 {
		t.Fatalf("PendingSlots = %d", n)
	}
	st.UpdateSlot(sl.TS, func(s *Slot) { s.Status = "running"; s.File = "a" })
	if n := len(st.PendingSlots()); n != 0 {
		t.Fatalf("运行中不应再是 pending: %d", n)
	}
	if got := st.RecentSlots(5); len(got) != 1 || got[0].Status != "running" {
		t.Fatalf("RecentSlots = %+v", got)
	}

	st.SkipPendingBefore(now+10, "跨天清理")
	if n := len(st.PendingSlots()); n != 0 {
		t.Fatalf("清理后 pending = %d", n)
	}
}

func TestEventsAppendAndTrim(t *testing.T) {
	cfg := testConfig(t)
	st, err := LoadState(cfg)
	if err != nil {
		t.Fatal(err)
	}
	st.AppendEvent(Event{TS: time.Now().AddDate(0, 0, -400).Unix(), Level: "info", Tag: "old", Msg: "expired"})
	for i := 0; i < 5; i++ {
		st.AppendEvent(Event{TS: time.Now().Unix(), Level: "info", Tag: "t", Msg: "m"})
	}
	if got := st.RecentEvents(10); len(got) != 6 {
		t.Fatalf("事件数 = %d", len(got))
	}

	st.TrimEvents(1<<20, 180)
	got := st.RecentEvents(10)
	if len(got) != 5 {
		t.Fatalf("按天数裁剪后事件数 = %d", len(got))
	}

	st.TrimEvents(120, 180)
	fi, err := os.Stat(st.eventPath())
	if err != nil {
		t.Fatal(err)
	}
	if fi.Size() > 120 {
		t.Fatalf("裁剪后文件仍为 %d 字节", fi.Size())
	}
	last := st.RecentEvents(1)
	if len(last) != 1 || last[0].Msg != "m" {
		t.Fatalf("应保留尾部事件，得到 %+v", last)
	}
}
