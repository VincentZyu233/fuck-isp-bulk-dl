package fibd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

const defaultUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

type FileSpec struct {
	Name    string  `yaml:"name"`
	URL     string  `yaml:"url"`
	SizeGB  float64 `yaml:"size_gb"`
	Mode    string  `yaml:"mode"`
	RangeGB float64 `yaml:"range_gb"`
}

type DownloadConfig struct {
	DailyFiles          int     `yaml:"daily_files"`
	MaxConcurrent       int     `yaml:"max_concurrent"`
	MaxDailyGB          float64 `yaml:"max_daily_gb"`
	MaxFileGB           float64 `yaml:"max_file_gb"`
	SpeedLimitMbps      float64 `yaml:"speed_limit_mbps"`
	ActiveHours         []int   `yaml:"active_hours"`
	MinGapMinutes       int     `yaml:"min_gap_minutes"`
	SlotGraceMinutes    int     `yaml:"slot_grace_minutes"`
	FileCooldownHours   int     `yaml:"file_cooldown_hours"`
	MaxAttempts         int     `yaml:"max_attempts"`
	BackoffBaseS        int     `yaml:"backoff_base_s"`
	BackoffMaxS         int     `yaml:"backoff_max_s"`
	SubstituteOnFailure *bool   `yaml:"substitute_on_failure"`
	ConnectTimeoutS     int     `yaml:"connect_timeout_s"`
	ReadTimeoutS        int     `yaml:"read_timeout_s"`
	TotalTimeoutS       int     `yaml:"total_timeout_s"`
	ProgressLogSeconds  int     `yaml:"progress_log_seconds"`
	UserAgent           string  `yaml:"user_agent"`
}

func (d *DownloadConfig) substituteOnFailure() bool {
	return d.SubstituteOnFailure == nil || *d.SubstituteOnFailure
}

type WebConfig struct {
	Host               string `yaml:"host"`
	Port               int    `yaml:"port"`
	AutoOpenBrowser    bool   `yaml:"auto_open_browser"`
	AllowManualTrigger bool   `yaml:"allow_manual_trigger"`
}

type StorageConfig struct {
	StatePath  string `yaml:"state_path"`
	MaxDiskMB  int    `yaml:"max_disk_mb"`
	MaxAgeDays int    `yaml:"max_age_days"`
}

type Config struct {
	Download DownloadConfig `yaml:"download"`
	Files    []FileSpec     `yaml:"files"`
	Web      WebConfig      `yaml:"web"`
	Storage  StorageConfig  `yaml:"storage"`
}

func LoadConfig() (*Config, error) {
	path := os.Getenv("FIBD_CONFIG")
	if strings.TrimSpace(path) == "" {
		path = filepath.Join("config", "config.yaml")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取配置失败 %s: %w", path, err)
	}
	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("解析配置失败 %s: %w", path, err)
	}
	cfg.applyDefaults()
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func (c *Config) applyDefaults() {
	d := &c.Download
	if d.DailyFiles <= 0 {
		d.DailyFiles = 10
	}
	if d.MaxConcurrent <= 0 {
		d.MaxConcurrent = 1
	}
	if d.MaxDailyGB <= 0 {
		d.MaxDailyGB = 100
	}
	if d.MaxFileGB <= 0 {
		d.MaxFileGB = 100
	}
	if len(d.ActiveHours) != 2 {
		d.ActiveHours = []int{9, 23}
	}
	if d.MinGapMinutes <= 0 {
		d.MinGapMinutes = 20
	}
	if d.SlotGraceMinutes <= 0 {
		d.SlotGraceMinutes = 45
	}
	if d.FileCooldownHours <= 0 {
		d.FileCooldownHours = 72
	}
	if d.MaxAttempts <= 0 {
		d.MaxAttempts = 3
	}
	if d.BackoffBaseS <= 0 {
		d.BackoffBaseS = 5
	}
	if d.BackoffMaxS <= 0 {
		d.BackoffMaxS = 300
	}
	if d.ConnectTimeoutS <= 0 {
		d.ConnectTimeoutS = 15
	}
	if d.ReadTimeoutS <= 0 {
		d.ReadTimeoutS = 60
	}
	if d.TotalTimeoutS <= 0 {
		d.TotalTimeoutS = 5400
	}
	if d.ProgressLogSeconds <= 0 {
		d.ProgressLogSeconds = 15
	}
	if strings.TrimSpace(d.UserAgent) == "" {
		d.UserAgent = defaultUserAgent
	}
	for i := range c.Files {
		f := &c.Files[i]
		f.Name = strings.TrimSpace(f.Name)
		f.URL = strings.TrimSpace(f.URL)
		f.Mode = strings.ToLower(strings.TrimSpace(f.Mode))
		if f.Mode == "" {
			f.Mode = "full"
		}
		if f.RangeGB <= 0 {
			f.RangeGB = 1.5
		}
	}
	if strings.TrimSpace(c.Web.Host) == "" {
		c.Web.Host = "127.0.0.1"
	}
	if c.Web.Port <= 0 {
		c.Web.Port = 61210
	}
	if strings.TrimSpace(c.Storage.StatePath) == "" {
		c.Storage.StatePath = filepath.Join("data", "state.json")
	}
	if c.Storage.MaxAgeDays <= 0 {
		c.Storage.MaxAgeDays = 180
	}
	if c.Storage.MaxDiskMB <= 0 {
		c.Storage.MaxDiskMB = 32
	}
}

func (c *Config) validate() error {
	if len(c.Files) == 0 {
		return fmt.Errorf("配置中未找到任何 files")
	}
	h := c.Download.ActiveHours
	if len(h) != 2 || h[0] < 0 || h[1] > 24 || h[0] >= h[1] {
		return fmt.Errorf("download.active_hours 必须是 [start, end] 且 0 <= start < end <= 24")
	}
	if c.Web.Port < 1 || c.Web.Port > 65535 {
		return fmt.Errorf("web.port 非法: %d", c.Web.Port)
	}
	seen := map[string]bool{}
	for i, f := range c.Files {
		if f.Name == "" || f.URL == "" {
			return fmt.Errorf("files[%d] 缺少 name 或 url", i)
		}
		if !strings.HasPrefix(f.URL, "http://") && !strings.HasPrefix(f.URL, "https://") {
			return fmt.Errorf("files[%d] url 必须以 http(s):// 开头", i)
		}
		if f.Mode != "full" && f.Mode != "range" {
			return fmt.Errorf("files[%d] mode 必须是 full 或 range", i)
		}
		if seen[f.Name] {
			return fmt.Errorf("files 中存在重复 name: %s", f.Name)
		}
		seen[f.Name] = true
	}
	return nil
}
