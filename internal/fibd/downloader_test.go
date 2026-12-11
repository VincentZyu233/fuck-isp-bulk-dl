package fibd

import (
	"context"
	"testing"
	"time"
)

func TestParseContentRangeTotal(t *testing.T) {
	cases := map[string]int64{
		"bytes 0-0/3945441440":     3945441440,
		"bytes 100-200/8606596466": 8606596466,
		"bytes 0-0/*":              0,
		"":                         0,
		"garbage":                  0,
	}
	for in, want := range cases {
		if got := parseContentRangeTotal(in); got != want {
			t.Fatalf("parseContentRangeTotal(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestParseRetryAfter(t *testing.T) {
	if d := parseRetryAfter("7"); d != 7*time.Second {
		t.Fatalf("秒数解析错误: %s", d)
	}
	future := time.Now().Add(90 * time.Second).UTC().Format(httpTimeFormat)
	if d := parseRetryAfter(future); d <= 0 || d > 90*time.Second {
		t.Fatalf("HTTP 日期解析错误: %s", d)
	}
	if d := parseRetryAfter("bad-value"); d != 0 {
		t.Fatalf("非法输入应为 0，得到 %s", d)
	}
}

const httpTimeFormat = "Mon, 02 Jan 2006 15:04:05 GMT"

func TestFmtBytes(t *testing.T) {
	if got := fmtBytes(3945441440); got != "3.95 GB" {
		t.Fatalf("fmtBytes = %s", got)
	}
	if got := fmtBytes(1500); got != "1.5 KB" {
		t.Fatalf("fmtBytes = %s", got)
	}
}

func TestThrottlerUnlimited(t *testing.T) {
	th := newThrottler(0)
	start := time.Now()
	if err := th.wait(context.Background(), 10<<20); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("不限速时不应等待")
	}
}

func TestThrottlerContextCancel(t *testing.T) {
	th := newThrottler(0.001) // 极低速率，制造长等待
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := th.wait(ctx, 10<<20); err == nil {
		t.Fatal("上下文取消时应返回错误")
	}
}
