# 🤖 AGENTS.md

给 AI 编码代理的项目约定。

## 📝 日志

- 所有终端日志走 `console.go` 的 `launch/info/planLog/downloadLog/netLog/statsLog/okLog/warnLog/errorLog/byeLog`，不要直接 `fmt.Println`。
- 运行期事件统一走 `Sink`（level, tag, msg）：同时输出终端、追加 `data/events.jsonl`、广播 SSE。新增 level 时记得在 `server.go` 的 `levelConsole` 注册。
- 风格与 `fuck-isp-tv-addict` 保持一致：emoji + 彩色 `[标签]` + 正文。

## 💾 数据与持久化

- **绝不把响应体写入磁盘**：只读进缓冲区并丢弃，仅统计字节数。
- 状态只能通过 `State` 的方法修改（`RecordAttempt/RecordBytes/RecordSuccess/RecordFailure/AddSlot/UpdateSlot/...`），不要在别处直接改字段。
- 落盘由 `State.saveLoop` 合并（2 秒），退出时 `state.Stop()` 会强制保存。新增字段记得加入 `persistedState`。
- 事件日志裁剪：`State.TrimEvents(maxBytes, maxAgeDays)`，启动与每 6 小时执行；限额来自 `storage.max_disk_mb` / `storage.max_age_days`。

## 🗓️ 调度模型

- 槽位唯一标识是 `Slot.TS`（Unix 秒，`State` 内保证唯一），不要随意复用。
- 一天只规划一次：启动时若有今天的 pending 槽位则沿用；跨天把旧 pending 标记 skipped。
- 失败替补受 `substitute_on_failure`、活动窗口、今日失败数限制，避免无限补。
- 手动触发有 1 分钟冷却，并检查活动窗口与今日流量上限。

## 🔨 构建 / 测试

```bash
go vet ./...
go test ./...
python scripts/build.py --out build   # windows/amd64 + linux/amd64
```

Go 1.24，仅依赖 `gopkg.in/yaml.v3`。发布由 `.github/workflows/release.yml` 在 `v*` tag 触发：GitHub Release 二进制 + GHCR 镜像。

## 📁 目录布局

- `cmd/fuck-isp-bulk-dl/`：入口 `main.go` 与 `version.go`（版本号须留在 main 包，`-X main.version` 才能生效）。
- `internal/fibd/`：配置、调度、下载、状态、HTTP API。
- `internal/webui/assets/`：通过 `//go:embed` 内嵌的前端文件；改动后需重新编译才生效。

## 🏷️ 版本

`version.go` 中的 `var version` 是唯一来源；构建时用 `-ldflags "-X main.version=..."` 覆盖。
