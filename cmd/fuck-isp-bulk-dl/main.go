package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	"github.com/VincentZyu233/fuck-isp-bulk-dl/internal/fibd"
)

func main() {
	var (
		cfgFlag   = flag.String("config", "", "配置文件路径（也可用环境变量 FIBD_CONFIG）")
		trigger   = flag.Bool("trigger", false, "启动后立即插入一次手动下载")
		noBrowser = flag.Bool("no-browser", false, "不自动打开浏览器")
		showVer   = flag.Bool("version", false, "打印版本后退出")
	)
	flag.Parse()

	if *showVer {
		fmt.Println(version)
		return
	}
	if *cfgFlag != "" {
		os.Setenv("FIBD_CONFIG", *cfgFlag)
	}

	cfg, err := fibd.LoadConfig()
	if err != nil {
		fibd.ErrorLog("配置", err.Error())
		os.Exit(1)
	}

	fibd.Launch("启动", fmt.Sprintf("fuck-isp-bulk-dl v%s（%s/%s）", version, runtime.GOOS, runtime.GOARCH))
	fibd.Info("配置", fmt.Sprintf("文件池 %d 个 · 每日 %d 个 · 窗口 %02d:00-%02d:00 · 最小间隔 %d 分钟",
		len(cfg.Files), cfg.Download.DailyFiles,
		cfg.Download.ActiveHours[0], cfg.Download.ActiveHours[1], cfg.Download.MinGapMinutes))
	fibd.Info("配置", fmt.Sprintf("流量上限 每日 %.0f GB · 单文件 %.0f GB · 并发 %d · 限速 %s",
		cfg.Download.MaxDailyGB, cfg.Download.MaxFileGB, cfg.Download.MaxConcurrent, speedText(cfg.Download.SpeedLimitMbps)))
	fibd.Info("存储", fmt.Sprintf("状态 %s · 日志上限 %d MB · 保留 %d 天",
		cfg.Storage.StatePath, cfg.Storage.MaxDiskMB, cfg.Storage.MaxAgeDays))
	fibd.Info("声明", "所有下载字节直接丢弃，不写入磁盘；仅用于自测下行流量")

	state, err := fibd.LoadState(cfg)
	if err != nil {
		fibd.ErrorLog("状态", err.Error())
		os.Exit(1)
	}
	state.TrimEvents(int64(cfg.Storage.MaxDiskMB)<<20, cfg.Storage.MaxAgeDays)
	state.Start()

	hub := fibd.NewHub()
	sink := fibd.NewSink(hub, state)
	dl := fibd.NewDownloader(cfg, state, sink)
	sched := fibd.NewScheduler(cfg, state, dl, sink)
	ws := fibd.NewWebServer(cfg, state, sched, hub, version)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go sched.Run(ctx)

	serveErr := make(chan error, 1)
	go func() {
		if err := ws.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
		}
	}()

	fibd.StatsLog("界面", "WebUI 已启动: "+ws.URL())
	if cfg.Web.AutoOpenBrowser && !*noBrowser {
		time.AfterFunc(500*time.Millisecond, func() { openBrowser(ws.URL()) })
	}
	if *trigger {
		time.AfterFunc(800*time.Millisecond, func() {
			ts, err := sched.Trigger(false)
			if err != nil {
				fibd.WarnLog("手动", "触发失败: "+err.Error())
				return
			}
			fibd.OKLog("手动", fmt.Sprintf("已插入手动槽位 %s", time.Unix(ts, 0).Format("15:04:05")))
		})
	}

	go func() {
		t := time.NewTicker(6 * time.Hour)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				state.TrimEvents(int64(cfg.Storage.MaxDiskMB)<<20, cfg.Storage.MaxAgeDays)
			}
		}
	}()

	exitCode := 0
	select {
	case <-ctx.Done():
	case err := <-serveErr:
		fibd.ErrorLog("界面", "HTTP 服务异常: "+err.Error())
		exitCode = 1
		stop()
	}

	fibd.ByeLog("退出", "正在关闭，保存状态…")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	_ = ws.Shutdown(shutdownCtx)
	cancel()
	<-sched.Done()
	sched.Wait()
	state.TrimEvents(int64(cfg.Storage.MaxDiskMB)<<20, cfg.Storage.MaxAgeDays)
	state.Stop()
	fibd.ByeLog("退出", "再见 👋")
	if exitCode != 0 {
		os.Exit(exitCode)
	}
}

func speedText(mbps float64) string {
	if mbps <= 0 {
		return "不限速"
	}
	return fmt.Sprintf("%.0f Mbps", mbps)
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err != nil {
		fibd.WarnLog("界面", "自动打开浏览器失败: "+err.Error())
		return
	}
	go cmd.Wait()
}
