# fuck-isp-bulk-dl

每天在随机时刻、从随机文件池里挑文件下载，把字节**直接丢弃**（不落盘），用于自测下行流量、对抗运营商 PCDN 上/下行比例误判。Go 单二进制，内置蓝色主题 WebUI。

> 本项目只做 GET / Range 下载，不上传、不跑 BT。请遵守当地法律法规与运营商服务条款，风险自负。

## 特性

- **每日随机计划**：分层抽样生成当天槽位，保证最小间隔；错过宽限时间自动跳过
- **随机选文件**：文件池 LRU + 冷却时间，失败自动换文件替补
- **礼貌重试**：尊重 `429 / Retry-After`，指数退避 + 抖动，单槽位可配最大尝试次数
- **零落盘**：所有响应体直接丢弃，只记录字节数；没有临时文件
- **流量护栏**：每日 GB 上限、单文件 GB 上限、可选 Mbps 限速、并发上限
- **WebUI（61210）**：实时日志（SSE）、手动触发、今日用量、文件池、槽位计划与最近记录
- **持久化**：`data/state.json` + `data/events.jsonl`，刷新 / 重启容器不丢；事件日志按 `max_disk_mb` 与 `max_age_days` 自动裁剪

## 快速开始（本机）

```bash
cp config/config.example.yaml config/config.yaml
go run ./cmd/fuck-isp-bulk-dl -trigger   # -trigger: 启动后立刻来一次，方便看效果
```

浏览器会自动打开 <http://127.0.0.1:61210>。常用参数：

```bash
go run ./cmd/fuck-isp-bulk-dl -config config/config.yaml   # 指定配置
go run ./cmd/fuck-isp-bulk-dl -no-browser                  # 不自动开浏览器
go run ./cmd/fuck-isp-bulk-dl -version                     # 打印版本
```

## 目录结构

```
cmd/fuck-isp-bulk-dl/   入口与版本号（main.go, version.go）
internal/fibd/          配置、调度、下载器、状态持久化、HTTP 服务
internal/webui/assets/  内嵌 WebUI（index.html, style.css, app.js）
config/                 配置示例
scripts/build.py        跨平台构建脚本
```

## 构建

```bash
python scripts/build.py --out build
```

只产出两个常用架构：

- `build/fuck-isp-bulk-dl-v0.1.7-windows-amd64.exe`
- `build/fuck-isp-bulk-dl-v0.1.7-linux-amd64`

GitHub Actions 在推送 `v*` tag 时会复用该脚本发布二进制，并构建镜像推到 GHCR：

```
ghcr.io/vincentzyu233/fuck-isp-bulk-dl:v0.1.7
ghcr.io/vincentzyu233/fuck-isp-bulk-dl:latest
```

## 配置说明

参考 [`config/config.example.yaml`](config/config.example.yaml)。核心字段：

| 字段 | 默认 | 说明 |
| --- | --- | --- |
| `download.daily_files` | 10 | 每天随机下载多少个文件 |
| `download.max_concurrent` | 1 | 并发下载数 |
| `download.max_daily_gb` | 100 | 每日流量软上限，达到后不再启动新槽位 |
| `download.max_file_gb` | 100 | 单次下载最大字节数（整文件模式会被截断） |
| `download.speed_limit_mbps` | 0 | 限速，0 = 不限速 |
| `download.active_hours` | `[9, 23]` | 本地时区活动窗口，`end` 可写 24 |
| `download.min_gap_minutes` | 20 | 槽位最小间隔，也是失败替补间隔 |
| `download.slot_grace_minutes` | 45 | 槽位过期宽限 |
| `download.file_cooldown_hours` | 72 | 同一文件优先避开最近 N 小时 |
| `download.substitute_on_failure` | true | 失败后用其它文件补一个槽位 |
| `web.host` / `web.port` | `127.0.0.1` / `61210` | 本机自用保持回环；容器/远程改 `0.0.0.0` |
| `web.auto_open_browser` | true | 启动自动开浏览器 |
| `web.allow_manual_trigger` | true | 允许 UI / `-trigger` 手动插入下载 |
| `storage.state_path` | `data/state.json` | 状态文件（同目录写 `events.jsonl`） |
| `storage.max_disk_mb` | 32 | 事件日志磁盘上限，超出保留尾部 |
| `storage.max_age_days` | 180 | 历史记录保留天数 |

文件池条目：

```yaml
files:
  - name: "任意唯一名字"
    url: "https://example.com/big-file.bin"  # 支持 GET / Range 即可
    size_gb: 4.0
    mode: "full"        # full: 整文件（受 max_file_gb 截断）
                        # range: 随机分片，分片大小 range_gb
    range_gb: 1.5       # mode=range 时生效
```

## 持久化与日志上限

- `data/state.json`：文件池统计、今日/历史用量、最近槽位。启动时读取，之后每 2 秒合并落盘（原子替换）。
- `data/events.jsonl`：终端与 WebUI 的同一份日志（NDJSON）。启动和每 6 小时按 `storage.max_disk_mb`（默认 32 MB）与 `storage.max_age_days`（默认 180 天）裁剪，保留尾部。
- 刷新页面、重启进程、重建容器（挂载 `data/` 卷）都不会丢日志和历史。

## Docker

```bash
docker run -d --name fibd --restart unless-stopped \
  -p 61210:61210 \
  -e TZ=Asia/Shanghai \
  -v /path/to/config:/app/config:ro \
  -v fibd-data:/app/data \
  ghcr.io/vincentzyu233/fuck-isp-bulk-dl:v0.1.7
```

- 容器内配置请把 `web.host` 改成 `0.0.0.0`、`auto_open_browser` 改成 `false`。
- 首次部署可 `cp config/config.example.yaml /path/to/config/config.yaml` 再改。
- 若 GHCR 包为私有，先 `docker login ghcr.io`（PAT 需要 `read:packages`），或把包可见性改为 public。

## MCSM / 直接运行

Linux amd64 二进制即可，工作目录下需要有 `config/config.yaml`：

```bash
/path/to/fuck-isp-bulk-dl-v0.1.7-linux-amd64
```

MCSM 实例的工作目录设为项目目录，启动命令指向该二进制；状态写入项目内 `data/`。

## HTTP 接口

| 路径 | 说明 |
| --- | --- |
| `GET /` | WebUI |
| `GET /api/status` | 今日用量、文件池、槽位、配置摘要 |
| `GET /api/events?limit=300` | 持久化日志尾部 |
| `GET /api/events/stream` | SSE 实时日志 |
| `POST /api/trigger` | 手动插入一个立即执行的槽位（受 `allow_manual_trigger` 限制，1 分钟冷却） |
| `POST /api/trigger?force=1` | 强制测试下载：忽略活动时间窗与今日额度（仍受单文件上限 / 限速 / 冷却约束） |
| `GET /api/healthz` | 健康检查 |

命令行触发示例（CI、Agent、临时想测下行均可）：

```bash
# 普通触发：只允许在活动窗口且未超今日额度
curl -X POST http://127.0.0.1:61210/api/trigger

# 强制测试：随时来一发真实下载，忽略时间窗与额度
curl -X POST 'http://127.0.0.1:61210/api/trigger?force=1'
# 等价 JSON 写法
curl -X POST -H 'Content-Type: application/json' -d '{"force":true}' http://127.0.0.1:61210/api/trigger
```

## 声明

仅用于个人网络环境自测下行流量。所有下载内容直接丢弃，不存储、不分发；请自行确认用途合法。
