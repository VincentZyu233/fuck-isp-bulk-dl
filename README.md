# 💾 fuck-isp-bulk-dl

每天在随机时刻、从随机文件池里挑文件下载，把字节**直接丢弃**（不落盘）。对抗傻逼运营商按上行/下行比例简单粗暴判定 PCDN 的操作：把下行刷上去，把比例拉回来。Go 单二进制，内置蓝色主题 WebUI。

> 本项目只做 GET / Range 下载，不上传、不跑 BT。请遵守当地法律法规与运营商服务条款，风险自负。

## 💡 初衷

傻逼运营商把上行限速了，据说是按**上行/下行比例**简单粗暴判断是否 PCDN 节点。那就他妈把下行刷上去，把比例拉回来。

本项目用「每天随机时刻、随机文件、下载即丢弃」的方式制造真实下行流量：字节只进内存、不落盘，额度与时间窗可配，适合在没有上行任务时把下行/上行比例拉回正常。

## 🧰 技术栈

[![Go](https://img.shields.io/badge/Go-1.24-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![net/http](https://img.shields.io/badge/net%2Fhttp-stdlib-00ADD8?logo=go&logoColor=white)](https://pkg.go.dev/net/http)
[![SSE](https://img.shields.io/badge/SSE-%E5%AE%9E%E6%97%B6%E6%97%A5%E5%BF%97-4B32C3?logo=serverless&logoColor=white)](#http-%E6%8E%A5%E5%8F%A3)
[![YAML](https://img.shields.io/badge/YAML-yaml.v3-CB171E?logo=yaml&logoColor=white)](https://pkg.go.dev/gopkg.in/yaml.v3)
[![Vanilla JS](https://img.shields.io/badge/WebUI-vanilla%20JS%20%2B%20CSS-F7DF1E?logo=javascript&logoColor=black)](internal/webui/assets)
[![Docker](https://img.shields.io/badge/Docker-GHCR-2496ED?logo=docker&logoColor=white)](https://ghcr.io/vincentzyu233/fuck-isp-bulk-dl)
[![GitHub Actions](https://img.shields.io/badge/GitHub%20Actions-CI-2088FF?logo=githubactions&logoColor=white)](.github/workflows/release.yml)

| 类别 | 技术 | 用途 |
|------|------|------|
| 语言 / 运行时 | Go 1.24（CGO 关闭） | 单二进制，windows/amd64 + linux/amd64 |
| HTTP / 实时推送 | 标准库 `net/http` + SSE | 状态 API、日志流、手动 / 强制触发 |
| 前端 | 原生 HTML / CSS / JS（`//go:embed` 内嵌） + jsDelivr 字体 | 蓝色主题面板、日志与槽位展示 |
| 配置 | [gopkg.in/yaml.v3](https://pkg.go.dev/gopkg.in/yaml.v3) | `config/config.yaml` 解析与校验 |
| 持久化 | JSON（原子替换）+ NDJSON | 状态、槽位、事件日志，按大小 / 天数裁剪 |
| 容器 | Docker（GHCR） | 非 root 运行，挂载 `config/` 与 `data/` |
| CI / 发布 | GitHub Actions + buildx | tag 触发：双平台二进制 + GHCR 镜像 |

## ✨ 特性

- **每日随机计划**：分层抽样生成当天槽位，保证最小间隔；错过宽限时间自动跳过
- **随机选文件**：文件池 LRU + 冷却时间，失败自动换文件替补
- **礼貌重试**：尊重 `429 / Retry-After`，指数退避 + 抖动，单槽位可配最大尝试次数
- **零落盘**：所有响应体直接丢弃，只记录字节数；没有临时文件
- **流量护栏**：每日 GB 上限、单文件 GB 上限、可选 Mbps 限速、并发上限
- **WebUI（61210）**：实时日志（SSE）、手动触发、今日用量、文件池、槽位计划与最近记录
- **流量趋势**：按小时持久化下行流量，WebUI 支持 24 小时 / 7 天 / 30 天柱状图，也可按任意时间范围查询
- **持久化**：`data/state.json` + `data/events.jsonl`，刷新 / 重启容器不丢；事件日志按 `max_disk_mb` 与 `max_age_days` 自动裁剪

## 🖼️ WebUI 预览

![fuck-isp-bulk-dl WebUI](docs/preview/webui.png)

蓝色主题面板：今日用量、槽位计划、文件池、最近记录与 SSE 实时日志。

## 🧠 零落盘原理与内存占用

### 🚫 下载的字节为什么不会写盘

本项目比「下载到 `/dev/null`」更彻底：**程序根本不创建任何数据文件，也不打开 `/dev/null` 或 `NUL`**。

- `consume` 只分配一块固定的 128KB 缓冲区，从 socket 读到的字节写进这块内存，下一轮循环直接覆盖；探测大小时用 `io.Copy(io.Discard, ...)` 读掉响应体。
- 数据路径只有：内核 socket 缓冲区 → 用户态 128KB 缓冲区 → 被下一块数据覆盖。没有 `open()`、没有文件页、没有 writeback。
- 作为对照：Linux 的 `/dev/null` 是字符设备（major/minor `1:3`），写入由内核直接丢弃，不分配文件页、不产生磁盘 I/O；Windows 的 `NUL` 是 I/O 管理器里的伪设备，`WriteFile` 立即返回成功。两者本质上都是「数据到此为止」，而本项目连这一步都省了。
- 磁盘上只有状态文件（`data/state.json`，几十 KB）和事件日志（`data/events.jsonl`，默认上限 32MB / 180 天，实测启动后约 12KB）。**下载多少 GB 与磁盘占用完全无关。**

### 📊 内存占用大概多少

- 单个静态编译的 Go 二进制，闲置时常驻 RSS 约 **5–10MB 量级**，下载中约 **10–25MB 量级**，且与文件大小无关：下 1.5GB 分片和 100GB 整文件用的是同一块 128KB 缓冲。内存只随 `max_concurrent` 并发数和 SSE 连接数小幅增长（每路下载约多一块 128KB 缓冲 + HTTP 连接开销），整体仍是几十 MB 量级，远小于 50MB。
- 内核页缓存里暂存的 socket 数据属于可回收内存，不构成进程压力。

> 实测内存占用：Win11 开发机闲置约 11MB、下载中约 22MB；生产 Linux 机器闲置约 3–5MB、下载中约 10–15MB。

<details>
<summary>💡 为什么看起来 Linux 占用更少？</summary>

- **统计口径不同**：Linux 的 cgroup / `docker stats` 会扣掉 inactive file cache，`ps` 的 RSS 只算真正驻留的页；Windows 的 `WorkingSet64` 把共享页和映射的 PE 镜像页也算进进程工作集。严格对比应该用 Linux 的 `PSS`（`/proc/pid/smaps_rollup`）对 Windows 的 `PrivateMemorySize64`，差距会明显缩小。
- **动态依赖不同**：Linux 上 CGO 关闭后是纯静态二进制，除了 vDSO 几乎不加载共享库；Windows 进程始终要映射 `ntdll.dll`、`kernel32.dll` 等系统 DLL，这些驻留页会计入 WorkingSet。它们实际是共享的，物理内存只有一份。
- **Go 归还内存的策略不同**：Linux 的 scavenger 用 `MADV_FREE` / `MADV_DONTNEED` 更积极地把空闲堆页还给内核；Windows 走 `VirtualFree` / decommit，加上工作集裁剪策略不同，闲置数字回落没那么「干净」。
- **结论**：真实额外内存差距可能只有几 MB，属于 DLL / 镜像页与统计口径；下载中差距反而缩小，因为此时 Go 堆和缓冲区才是大头，平台差异被摊薄。整体仍是同一数量级。

</details>

## 🚀 快速开始（本机）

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

## 📁 目录结构

```
cmd/fuck-isp-bulk-dl/   入口与版本号（main.go, version.go）
internal/fibd/          配置、调度、下载器、状态持久化、HTTP 服务
internal/webui/assets/  内嵌 WebUI（index.html, style.css, app.js）
config/                 配置示例
scripts/build.py        跨平台构建脚本
```

## 🔨 构建

```bash
python scripts/build.py --out build
```

只产出两个常用架构：

- `build/fuck-isp-bulk-dl-v0.1.9-windows-amd64.exe`
- `build/fuck-isp-bulk-dl-v0.1.9-linux-amd64`

GitHub Actions 在推送 `v*` tag 时会复用该脚本发布二进制，并构建镜像推到 GHCR：

```
ghcr.io/vincentzyu233/fuck-isp-bulk-dl:v0.1.9
ghcr.io/vincentzyu233/fuck-isp-bulk-dl:latest
```

## ⚙️ 配置说明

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

## 💾 持久化与日志上限

- `data/state.json`：文件池统计、今日/历史用量、小时流量分桶（保留 35 天）、最近槽位。启动时读取，之后每 2 秒合并落盘（原子替换）。
- `data/events.jsonl`：终端与 WebUI 的同一份日志（NDJSON）。启动和每 6 小时按 `storage.max_disk_mb`（默认 32 MB）与 `storage.max_age_days`（默认 180 天）裁剪，保留尾部。
- 刷新页面、重启进程、重建容器（挂载 `data/` 卷）都不会丢日志和历史。

## 🐳 Docker

```bash
docker run -d --name fibd --restart unless-stopped \
  -p 61210:61210 \
  -e TZ=Asia/Shanghai \
  -v /path/to/config:/app/config:ro \
  -v fibd-data:/app/data \
  ghcr.io/vincentzyu233/fuck-isp-bulk-dl:v0.1.9
```

- 容器内配置请把 `web.host` 改成 `0.0.0.0`、`auto_open_browser` 改成 `false`。
- 首次部署可 `cp config/config.example.yaml /path/to/config/config.yaml` 再改。
- 若 GHCR 包为私有，先 `docker login ghcr.io`（PAT 需要 `read:packages`），或把包可见性改为 public。

## 🖥️ MCSM / 直接运行

Linux amd64 二进制即可，工作目录下需要有 `config/config.yaml`：

```bash
/path/to/fuck-isp-bulk-dl-v0.1.9-linux-amd64
```

MCSM 实例的工作目录设为项目目录，启动命令指向该二进制；状态写入项目内 `data/`。

## 🌐 HTTP 接口

| 路径 | 说明 |
| --- | --- |
| `GET /` | WebUI |
| `GET /api/status` | 今日用量、文件池、槽位、配置摘要 |
| `GET /api/traffic?range=24h\|7d\|30d` | 下行流量分桶（≤48h 按小时，否则按天）；也支持 `from`/`to`（Unix 秒）自定义范围 |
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

## ⚠️ 声明

> [!WARNING]
> **叠加声明：本工具仅供学习研究，请自行斟酌使用，出事了别怪作者。**
>
> - 使用本工具可能违反你的运营商服务合约（如被判定为 PCDN / 异常流量刷量），可能导致限速、停网、封号乃至法律纠纷，一切后果由使用者自行承担。
> - 所有下载内容直接丢弃，不存储、不分发；作者不对任何直接或间接损失负责，也不提供任何形式的担保。
> - 本项目采用 [MIT License](LICENSE)，在许可证范围内按「现状」提供。
> - 继续使用即代表你已阅读并同意以上全部条款。
