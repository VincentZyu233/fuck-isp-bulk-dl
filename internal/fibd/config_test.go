package fibd

import "testing"

func baseConfig() *Config {
	return &Config{
		Files: []FileSpec{
			{Name: "a", URL: "https://example.com/a"},
			{Name: "b", URL: "https://example.com/b", Mode: "range"},
		},
	}
}

func TestApplyDefaults(t *testing.T) {
	cfg := baseConfig()
	cfg.applyDefaults()
	if cfg.Download.DailyFiles != 10 || cfg.Download.MaxConcurrent != 1 || cfg.Download.MaxFileGB != 100 {
		t.Fatalf("默认值异常: %+v", cfg.Download)
	}
	if cfg.Web.Port != 61210 {
		t.Fatalf("默认端口 = %d", cfg.Web.Port)
	}
	if cfg.Files[0].Mode != "full" || cfg.Files[1].Mode != "range" {
		t.Fatalf("mode 默认值异常: %+v", cfg.Files)
	}
	if cfg.Files[1].RangeGB != 1.5 {
		t.Fatalf("range_gb 默认值异常: %v", cfg.Files[1].RangeGB)
	}
	if err := cfg.validate(); err != nil {
		t.Fatalf("默认配置应通过校验: %v", err)
	}
}

func TestValidateRejectsBadInput(t *testing.T) {
	cfg := baseConfig()
	cfg.Download.ActiveHours = []int{23, 9}
	cfg.applyDefaults()
	if err := cfg.validate(); err == nil {
		t.Fatal("倒置的时间窗应校验失败")
	}

	cfg = baseConfig()
	cfg.Files[1].Name = "a"
	cfg.applyDefaults()
	if err := cfg.validate(); err == nil {
		t.Fatal("重复 name 应校验失败")
	}

	cfg = baseConfig()
	cfg.Files[0].URL = "ftp://example.com/a"
	cfg.applyDefaults()
	if err := cfg.validate(); err == nil {
		t.Fatal("非 http(s) URL 应校验失败")
	}

	cfg = baseConfig()
	cfg.Files[0].Mode = "chunk"
	cfg.applyDefaults()
	if err := cfg.validate(); err == nil {
		t.Fatal("非法 mode 应校验失败")
	}
}
