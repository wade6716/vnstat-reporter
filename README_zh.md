# vnStat Reporter（服务器流量日报监控）

[English](README.md) | 简体中文

[![CI](https://github.com/wade6716/vnstat-reporter/actions/workflows/ci.yml/badge.svg)](https://github.com/wade6716/vnstat-reporter/actions/workflows/ci.yml)
[![Release](https://github.com/wade6716/vnstat-reporter/actions/workflows/release.yml/badge.svg)](https://github.com/wade6716/vnstat-reporter/releases)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)
[![Go 1.23+](https://img.shields.io/badge/Go-1.23%2B-00ADD8.svg)](go.mod)

基于 `vnStat` 的轻量级、**支持自定义时区**的服务器网络流量日报与计费周期监控工具。支持 **邮件（SMTP HTML / 纯文本）** 和 **Telegram Bot** 双通道推送，内置套餐配额追踪、用量预测、异常突增告警、多网卡汇总以及开箱即用的 **Docker Compose** 部署。

---

## 核心特性

- **账单周期与日报展示时区解耦**：支持任意 IANA 时区配置运营商账单重置边界（`RESET_TIMEZONE`，如 `America/Toronto`、`Asia/Shanghai`、`UTC`）和重置日（`1–31`），并可通过可选的 `REPORT_TIMEZONE`（留空则继承 `RESET_TIMEZONE`）独立指定每日切日、近期每日明细、`--daemon` 定时推送及异常窗口展示的本地时区。重置日为 `29/30/31` 时遇 2 月或小月自动钳位至月末，相邻周期无缝衔接。
- **跨时区小时级精度**：当 `RESET_TIMEZONE` 或 `REPORT_TIMEZONE` 与服务器系统时区不一致时，自动利用 `vnStat` 小时级数据精确切分重置日与每日自然日边界；超出小时保留范围的历史周期安全回退至日记录且不重复统计。
- **重置日自动结单**：支持 `today` 和 `yesterday`（T-1）两种统计口径。在 `today` 模式下，重置日当天会自动附带**上一计费周期的最终结单汇总**，不再漏看上月总用量。
- **配额管理、计费规则与预测**：
  - 适配主流 VPS 计费口径：`both`（双向累计 `RX + TX`）、`max`（单向取大 `max(RX, TX)`）、`tx`（仅出站）、`rx`（仅入站）。
  - 支持二进制单位 `GiB`（1024³）和十进制单位 `GB`（1000³）。
  - 自动计算配额已用百分比、剩余流量、剩余日均可用预算及**按当前速率预计周期总消耗**。
- **智能告警与高频实时异常检测**：
  - 支持自定义多级配额阈值告警（如 `80%`、`95%`、`100%`）与单日流量突增异常检测。
  - **高频实时异常流量告警**：在 `--daemon` 模式下支持按分钟级频率（默认每 `5m`）监控最近滑动窗口流量（默认 `15m`，支持 5 分钟倍数与小时级窗口，vnStat v1 自动回退小时级），基于**滚动历史中位数**自动识别流量突增，同时支持可选绝对流量硬上限、冷却期去重、严重升级突破冷却以及流量恢复正常通知。
  - 触发告警时自动取消 Telegram 静音，确保重要告警不被漏看；支持通过 `ANOMALY_NOTIFY_CHANNELS` 单独指定告警推送渠道（如仅发邮件）。
- **多渠道推送**：
  - **邮件（SMTP）**：自动适配 SSL（`465`）与 STARTTLS（`587`），提供带进度条和近 7 日明细表的响应式 HTML 邮件（同时附带纯文本兜底），支持多收件人、超时控制与失败重试。
  - **Telegram Bot**：专为移动端优化的 HTML 排版消息，支持多聊天对象、超级群组话题（`message_thread_id`）、自定义反代 API 地址与 HTTP/HTTPS 代理、超长消息自动分段，并在异常日志中自动脱敏 Token。
- **Docker Compose 与内置时区调度器**：内置 `--daemon` 常驻调度模式（`SCHEDULE_TIME` 按 `REPORT_TIMEZONE` 计算，未配置时默认继承 `RESET_TIMEZONE`，自动兼容夏令时），无需在宿主机配置 cron；同时支持「挂载宿主机 vnStat 数据库」和「容器自包含 vnstatd」两种模式。
- **多网卡与多机管理**：支持同时监控多张网卡（如 `eth0,wg0`）并展示分项明细，通过 `SERVER_NAME` 区分不同服务器。

---

## 快速开始：Docker Compose（推荐）

### 方式一：复用宿主机已有的 `vnStat`（推荐，零额外权限）

先确保宿主机已安装并启动 `vnstat`（`sudo apt install -y vnstat && sudo systemctl enable --now vnstat`）：

```bash
git clone https://github.com/wade6716/vnstat-reporter.git
cd vnstat-reporter
cp .env.example .env
chmod 600 .env
# 编辑 .env，配置 RESET_DAY、RESET_TIMEZONE、可选 REPORT_TIMEZONE、月配额以及邮件 / Telegram 凭证
```

本地预览（不实际推送）：

```bash
docker compose run --rm vnstat-reporter --dry-run
docker compose run --rm vnstat-reporter --dry-run --format telegram
```

后台启动内置时区定时调度：

```bash
docker compose up -d
docker compose logs -f
```

> **跨时区高精度提示**：`vnStat` 2.x 默认保留最近 4 天的小时级数据（`HourlyDays 4`），已足够保证跨时区下「当日 / 昨日 / 近期每日明细 / 重置日」的小时级精度。如果宿主机系统时区与 `RESET_TIMEZONE` 不同，且希望**整个计费周期（30 天）**都达到小时级精度，可在 `/etc/vnstat.conf` 中设置 `HourlyDays 35` 并重启 `vnstatd`。

### 方式二：全容器化独立模式（宿主机无需安装 `vnStat`）

如果宿主机未安装 `vnstat`，可以直接使用 [docker-compose.standalone.yml](docker-compose.standalone.yml)（容器内以 `network_mode: host` 自动运行 `vnstatd`）：

```bash
docker compose -f docker-compose.standalone.yml up -d
```

---

## 快速开始：直接部署（二进制 / Go 源码）

### 方式一：下载预编译静态二进制（推荐）

从 [GitHub Releases](https://github.com/wade6716/vnstat-reporter/releases) 下载对应架构（`linux_amd64` 或 `linux_arm64`）压缩包：

```bash
tar -xzf vnstat-reporter_*_linux_amd64.tar.gz
sudo install -m 0755 vnstat-reporter /usr/local/bin/vnstat-reporter
cp .env.example .env && chmod 600 .env
```

### 方式二：从源码编译

环境准备：**Go 1.23+** 以及 [vnStat](https://humdi.net/vnstat/)（需启动 `vnstatd` 服务）。

```bash
git clone https://github.com/wade6716/vnstat-reporter.git
cd vnstat-reporter
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o vnstat-reporter ./cmd/vnstat-reporter
cp .env.example .env && chmod 600 .env
```

常用命令：

```bash
# 预览纯文本报告
./vnstat-reporter --dry-run

# 预览 Telegram 消息格式
./vnstat-reporter --dry-run --format telegram

# 预览英文报告并模拟指定日期（例如测试重置日）
./vnstat-reporter --dry-run --lang en --date 2026-12-01

# 预览上一完整计费周期结单
./vnstat-reporter --dry-run --prev-cycle

# 立即执行并推送一次日报
./vnstat-reporter

# 使用内置时区调度器常驻运行
./vnstat-reporter --daemon
```

---

## Telegram Bot 配置指南

1. 在 Telegram 中找到 [@BotFather](https://t.me/BotFather)，发送 `/newbot` 创建机器人并获取 `TELEGRAM_BOT_TOKEN`。
2. 给你的机器人发送一条消息（或将其拉入目标群组/频道）。
3. 获取目标 `TELEGRAM_CHAT_ID`（可通过 `@userinfobot`、`@getidsbot`，或在给机器人发消息后访问 `https://api.telegram.org/bot<TOKEN>/getUpdates` 查看 `chat.id`）。
4. 将 `TELEGRAM_BOT_TOKEN` 和 `TELEGRAM_CHAT_ID` 填入 `.env`。
5. 可选高级项：
   - `TELEGRAM_TOPIC_ID`：发送到开启话题（Forum）功能的超级群组时指定子话题 ID。
   - `TELEGRAM_API_BASE`：若服务器无法直连 `api.telegram.org`，可填写自建反代地址。
   - `TELEGRAM_PROXY`：配置 HTTP/HTTPS 代理（如 `http://127.0.0.1:7890`）。
   - `TELEGRAM_INTERACTIVE`：默认开启（`true`）—— 每条流量/告警消息下方自动附带「🔄 刷新」按钮，且在 `--daemon` / Docker 模式下自动注册聊天框左侧的弹出菜单（`/report`、`/today`、`/yesterday`、`/prev`、`/anomaly`、`/help`）并监听刷新与指令（仅响应 `TELEGRAM_CHAT_ID` 白名单会话）。若多台 VPS 共用同一 Bot Token，建议仅在一台开启，其余设为 `false`。

---

## 配置项说明

所有配置均从 `.env` 或系统环境变量读取，代码中不包含任何敏感信息。

| 配置项 | 默认值 | 说明 |
| --- | --- | --- |
| `SERVER_NAME` | 系统主机名 | 服务器显示名称，用于多台 VPS 区分来源 |
| `TRAFFIC_INTERFACE` | `eth0` | 监控网卡名，多个用英文逗号分隔（如 `eth0,wg0`） |
| `VNSTAT_BIN` | `vnstat` | `vnstat` 可执行文件路径 |
| `RESET_DAY` | `1` | 每月流量重置日（`1–31`，小月/2月自动钳位至月末） |
| `RESET_TIMEZONE` | `UTC` | 运营商账单重置日与月计费周期边界使用的 IANA 时区（如 `America/Toronto`、`Asia/Shanghai`） |
| `REPORT_TIMEZONE` | 继承 `RESET_TIMEZONE` | 可选，每日切日、近期每日明细、`SCHEDULE_TIME` 与异常告警展示所用的 IANA 时区（留空继承 `RESET_TIMEZONE`） |
| `VNSTAT_TIMEZONE` | 服务器本地时区 | 可选，显式指定解析 `vnstat` 时间戳所用的时区 |
| `REPORT_MODE` | `today` | `today`（按 `REPORT_TIMEZONE` 统计至当日，适合 23:55 触发）或 `yesterday`（统计至昨日 T-1，适合次日 00:10~09:00 触发） |
| `SEND_PREV_CYCLE_ON_RESET` | `true` | `REPORT_MODE=today` 时，重置日（按 `RESET_TIMEZONE`）当天自动附带上一周期最终结单 |
| `SCHEDULE_TIME` | `00:10` | `--daemon` / Docker 每日触发时间（`HH:MM`，按 `REPORT_TIMEZONE` 计算，未设时继承 `RESET_TIMEZONE`，支持逗号分隔） |
| `RUN_ON_START` | `false` | `--daemon` / 容器启动时立即发送一次日报 |
| `START_VNSTATD` | `false` | 仅 Docker：是否在容器内启动自带的 `vnstatd` |
| `MONTHLY_LIMIT` | `0` | 月流量配额，单位同 `TRAFFIC_UNIT`（`0` 表示不限制） |
| `BILLING_MODE` | `both` | 计费规则：`both`（双向）、`max`（单向取大）、`tx`（仅出站）、`rx`（仅入站） |
| `TRAFFIC_UNIT` | `GiB` | 统计与展示单位：`GiB`（1024³）或 `GB`（1000³） |
| `ALERT_THRESHOLDS` | `80,95,100` | 配额告警百分比阈值，逗号分隔 |
| `DAILY_SURGE_MULTIPLIER` | `3.0` | 单日流量达到周期日均的 N 倍时触发异常突增告警（`0` 为关闭） |
| `DAILY_SURGE_MIN` | `5.0` | 触发单日突增告警的最低流量门槛（单位同 `TRAFFIC_UNIT`） |
| `TREND_DAYS` | `7` | 报告中展示最近 N 天的每日明细（`0` 为隐藏） |
| `ANOMALY_ENABLED` | `false` | 是否在 `--daemon` / Docker 模式下启用高频异常流量监控（`--check-anomaly` 始终有效） |
| `ANOMALY_CHECK_INTERVAL` | `5m` | `--daemon` 模式下高频检测间隔（支持 `5m`/`10m`/`1h` 或纯数字分钟，最小 `1m`） |
| `ANOMALY_WINDOW` | `15m` | 异常判定统计窗口（5 分钟倍数如 `5m`/`15m`/`30m`，或小时级 `1h`/`2h`；无 5 分钟数据时自动回退 `1h`） |
| `ANOMALY_BASELINE_HOURS` | `24` | 计算滚动历史中位数基线的回看小时数 |
| `ANOMALY_MULTIPLIER` | `5.0` | 窗口流量达到历史中位数的 N 倍时触发告警（`0` 为关闭倍率判定） |
| `ANOMALY_MIN_TRAFFIC` | `1.0` | 触发基线异常告警的最低窗口流量门槛（单位同 `TRAFFIC_UNIT`） |
| `ANOMALY_ABS_LIMIT` | `0` | 可选，单窗口绝对流量硬上限（单位同 `TRAFFIC_UNIT`，`0` 关闭；超限立即触发严重告警） |
| `ANOMALY_MIN_SAMPLES` | `6` | 启用基线倍率判定所需的最小历史窗口样本数（冷启动保护） |
| `ANOMALY_CONSECUTIVE_HITS` | `1` | 连续命中多少次检测后发送告警（默认 `1` 次立即告警） |
| `ANOMALY_COOLDOWN` | `60m` | 告警冷却时间（冷却期内抑制重复发送） |
| `ANOMALY_ESCALATION_FACTOR` | `2.0` | 冷却期内突破抑制的升级倍率（达到上次告警流量的 N 倍或升至 Critical 时立即补发，`0` 关闭） |
| `ANOMALY_NOTIFY_RECOVERY` | `true` | 异常结束后流量回落至阈值 80% 以下时是否发送恢复通知 |
| `ANOMALY_NOTIFY_CHANNELS` | 跟随 `NOTIFY_CHANNELS` | 可选，单独指定异常告警推送渠道（如 `email`） |
| `ANOMALY_STATE_FILE` | 系统临时目录 | 可选，冷却与恢复状态持久化文件路径（设为 `memory` 仅存内存） |
| `REPORT_LANG` | `zh` | 报告语言：`zh`（中文）或 `en`（英文） |
| `NOTIFY_CHANNELS` | 自动识别 | 启用的推送渠道：`email,telegram`（留空则自动启用配置完整的渠道） |
| `SMTP_SERVER` | — | SMTP 服务器地址（如 `smtp.example.com`） |
| `SMTP_PORT` | `465` | `465` 自动走 SSL，其他端口（如 `587`）走 STARTTLS |
| `SMTP_USER` | — | SMTP 登录账号 / 发件邮箱 |
| `SMTP_PASS` | — | SMTP 密码或授权码 |
| `RECEIVER_EMAIL` | — | 收件人邮箱，支持逗号分隔多个邮箱 |
| `SMTP_FROM_NAME` | `vnStat Reporter` | 邮件发件人显示名 |
| `SMTP_USE_HTML` | `true` | 是否发送响应式 HTML 邮件（同时保留纯文本版本） |
| `SMTP_TIMEOUT` | `30` | SMTP 超时时间（秒） |
| `TELEGRAM_BOT_TOKEN` | — | 从 `@BotFather` 获取的 Bot Token |
| `TELEGRAM_CHAT_ID` | — | 目标 Chat ID，支持逗号分隔多个 ID |
| `TELEGRAM_TOPIC_ID` | — | 可选，超级群组话题 ID（`message_thread_id`） |
| `TELEGRAM_API_BASE` | `https://api.telegram.org` | 可选，自定义 Telegram Bot API 反代地址 |
| `TELEGRAM_PROXY` | — | 可选，HTTP/HTTPS 代理地址 |
| `TELEGRAM_DISABLE_NOTIFICATION` | `false` | 常规日报静音发送（触发告警时仍会响铃提醒） |
| `TELEGRAM_TIMEOUT` | `20` | Telegram 请求超时时间（秒） |
| `TELEGRAM_INTERACTIVE` | `true` | 消息附带「刷新」按钮，并在 `--daemon` 模式下注册左侧指令菜单与监听刷新请求 |
| `RETRY_COUNT` | `3` | 推送失败重试次数 |
| `RETRY_DELAY` | `5` | 重试间隔（秒） |
| `LOG_FILE` | — | 可选，日志文件路径 |

---

## 命令行参数

```text
usage: vnstat-reporter [-h] [--version] [--env ENV] [--dry-run]
                       [--format {text,html,telegram}] [--date DATE]
                       [--prev-cycle] [--channel CHANNEL] [--lang {zh,en}]
                       [--check-anomaly] [--daemon] [-v]
```

常用异常检测调试命令：

```bash
# 本地检测当前时段是否存在异常流量（不实际推送，不写入冷却状态）
./vnstat-reporter --check-anomaly --dry-run

# 预览异常告警邮件 HTML / Telegram 格式
./vnstat-reporter --check-anomaly --dry-run --format html
./vnstat-reporter --check-anomaly --dry-run --format telegram

# 执行一次真实异常检测，并仅通过邮件发送告警
./vnstat-reporter --check-anomaly --channel email
```

---

## 宿主机 Cron / Systemd 部署（非 Docker）

### Cron

```cron
# 每日流量日报（配合 REPORT_MODE=yesterday，每天 00:10 执行）
10 0 * * * cd /opt/vnstat-reporter && /usr/local/bin/vnstat-reporter >> /var/log/vnstat-reporter.log 2>&1

# 高频实时异常流量检测（每 5 分钟执行一次，自动通过状态文件实现冷却与恢复通知）
*/5 * * * * cd /opt/vnstat-reporter && /usr/local/bin/vnstat-reporter --check-anomaly >> /var/log/vnstat-reporter.log 2>&1
```

### Systemd 常驻服务（内置调度器模式）

`/etc/systemd/system/vnstat-reporter.service`：

```ini
[Unit]
Description=vnStat Reporter Daemon
After=network-online.target vnstat.service

[Service]
Type=simple
WorkingDirectory=/opt/vnstat-reporter
ExecStart=/usr/local/bin/vnstat-reporter --daemon
Restart=on-failure
RestartSec=10

[Install]
WantedBy=multi-user.target
```

---

## 版本维护与自动发版（GitHub Actions CI/CD）

本项目在仓库内统一维护版本号与发行更新说明，CI/CD 自动读取并校验：

- **唯一版本号来源**：[internal/version/version.go](internal/version/version.go) 中的 `Version`（CLI 与 [cmd/release-meta/main.go](cmd/release-meta/main.go) 直接共享）。
- **发行更新说明来源**：[CHANGELOG.md](CHANGELOG.md)（Keep a Changelog 规范，发版工作流通过 `cmd/release-meta` 自动提取对应版本章节）。

### 发版流程

1. 修改 `internal/version/version.go` 中的 `Version`（例如改为 `"2.1.0"`）。
2. 在 `CHANGELOG.md` 中新增对应的 `## [2.1.0] - YYYY-MM-DD` 更新说明。
3. 本地校验：
   ```bash
   go run ./cmd/release-meta check
   go vet ./...
   go test -race -v ./...
   ```
4. 提交并推送至 `main` 分支（或手动推送 `v2.1.0` 标签）。
5. **GitHub Actions**（[release.yml](.github/workflows/release.yml)）将自动完成：
   - 自动读取 `Version` 并从 `CHANGELOG.md` 提取该版本的发行说明；
   - 运行 `go vet` 及带竞态检测的全量单元测试；
   - 构建并推送多架构（`linux/amd64`、`linux/arm64`）Docker 镜像到 `ghcr.io/wade6716/vnstat-reporter`（自动打标 `v2.1.0`、`2.1`、`2`、`latest`；若配置了 `DOCKERHUB_USERNAME` 和 `DOCKERHUB_TOKEN` Secret 也会同步推送 Docker Hub）；
   - 交叉编译静态 Linux `amd64` / `arm64` 二进制压缩包与 `checksums.txt`，自动创建 `v2.1.0` 标签并发布 GitHub Release。

---

## 开发与测试

```bash
go vet ./...
go test -race -v ./...
go run ./cmd/release-meta check
```

## 安全与开源协议

- 请勿将 `.env` 或任何真实凭证提交至仓库；异常日志会对 SMTP 密码和 Telegram Bot Token 自动脱敏。
- 本项目基于 [MIT License](LICENSE) 开源。
