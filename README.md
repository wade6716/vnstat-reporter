# vnStat Reporter

English | [简体中文](README_zh.md)

[![CI](https://github.com/wade6716/vnstat-reporter/actions/workflows/ci.yml/badge.svg)](https://github.com/wade6716/vnstat-reporter/actions/workflows/ci.yml)
[![Release](https://github.com/wade6716/vnstat-reporter/actions/workflows/release.yml/badge.svg)](https://github.com/wade6716/vnstat-reporter/releases)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)
[![Go 1.23+](https://img.shields.io/badge/Go-1.23%2B-00ADD8.svg)](go.mod)

A lightweight, **timezone-aware** server network traffic daily report and billing cycle monitor built on `vnStat`. Supports **Email (SMTP HTML/Plain)** and **Telegram Bot** notifications, monthly quota tracking, usage forecasting, anomaly alerts, multi-interface aggregation, and ready-to-run **Docker Compose** deployment.

---

## Features

- **Timezone-Aware Billing Cycle & Local Daily Reporting**: Configure any IANA timezone (`RESET_TIMEZONE`, e.g. `America/Toronto`, `Asia/Shanghai`, `UTC`) and reset day (`1–31`) for your provider's billing cycle, plus an optional `REPORT_TIMEZONE` (defaults to `RESET_TIMEZONE`) for daily cutoffs, recent daily breakdown, `--daemon` schedule, and anomaly window display. Month-end reset days (29/30/31) are automatically clamped for shorter months (such as February) with zero gaps or overlaps.
- **Cross-Timezone Hourly Precision**: When `RESET_TIMEZONE` or `REPORT_TIMEZONE` differs from your server's OS timezone, vnStat Reporter automatically uses `vnStat` hourly buckets when covered for exact reset and daily boundaries, and safely falls back to daily buckets without double counting.
- **Reset-Day Closing Summary**: Supports both `today` and `yesterday` (`T-1`) cutoff modes. In `today` mode, reset day reports automatically attach the **previous cycle's final closing summary** so you never miss the monthly total.
- **Quota, Billing Modes & Forecasting**:
  - Supports all common VPS billing models: `both` (`RX + TX`), `max` (`max(RX, TX)`), `tx` (outbound only), `rx` (inbound only).
  - Supports both binary (`GiB`) and decimal (`GB`) units.
  - Calculates used percentage, remaining quota, daily remaining budget, and projected end-of-cycle total.
- **Smart Alerts & Real-Time Anomaly Detection**:
  - Configurable quota threshold warnings & critical alerts (e.g., `80%`, `95%`, `100%`) and single-day surge detection.
  - **High-Frequency Real-Time Anomaly Alerting**: Continuously checks recent sliding-window traffic in `--daemon` mode (default every `5m` over a `15m` window; supports 5-minute multiples and hourly windows with automatic hourly fallback for vnStat v1) against a **rolling historical median baseline**, with optional absolute hard cap, cooldown deduplication, escalation override, and automatic recovery notifications.
  - Alerts override Telegram silent mode automatically, and `ANOMALY_NOTIFY_CHANNELS` lets you route anomaly alerts independently (e.g., `email` only).
- **Multi-Channel Notifications**:
  - **Email (SMTP)**: Auto SSL (`465`) / STARTTLS (`587`), responsive HTML email with progress bars & 7-day breakdown table (with plain-text fallback), multi-recipient support, timeout & retry.
  - **Telegram Bot**: Clean mobile-friendly HTML messages, multi-chat support, supergroup forum topic (`message_thread_id`), custom API base URL & HTTP/HTTPS proxy support, automatic message splitting, and token redaction in logs.
- **Docker Compose & Built-In Scheduler**: Run continuously with `--daemon` (`SCHEDULE_TIME` evaluated directly in `REPORT_TIMEZONE`, defaulting to `RESET_TIMEZONE`, DST-safe) — no host cron required! Supports both read-only host `vnStat` DB mounting and self-contained Docker mode.
- **Multi-Interface & Multi-Server**: Monitor multiple interfaces (`eth0,wg0`) and tag each host with `SERVER_NAME`.

---

## Quick Start with Docker Compose (Recommended)

### Mode A: Use Host's Existing `vnStat` (Recommended, Zero Extra Privileges)

Make sure `vnstat` is installed and running on the host (`sudo apt install -y vnstat && sudo systemctl enable --now vnstat`):

```bash
git clone https://github.com/wade6716/vnstat-reporter.git
cd vnstat-reporter
cp .env.example .env
chmod 600 .env
# Edit .env with your RESET_DAY, RESET_TIMEZONE, optional REPORT_TIMEZONE, quota, and Email/Telegram credentials
```

Preview without sending any messages:

```bash
docker compose run --rm vnstat-reporter --dry-run
docker compose run --rm vnstat-reporter --dry-run --format telegram
```

Start the background timezone-aware scheduler:

```bash
docker compose up -d
docker compose logs -f
```

> **Cross-Timezone Accuracy Tip**: By default, `vnStat` 2.x keeps 4 days of hourly history (`HourlyDays 4`), which already guarantees exact single-day, recent-day, and reset-day calculations across timezones. If your server OS timezone differs from `RESET_TIMEZONE` and you want **full-month** hourly precision, set `HourlyDays 35` in `/etc/vnstat.conf` and restart `vnstatd`.

### Mode B: Standalone Docker Mode (No Host `vnStat` Required)

If you don't want to install `vnstat` on the host, use [docker-compose.standalone.yml](docker-compose.standalone.yml) (runs `vnstatd` inside the container with `network_mode: host`):

```bash
docker compose -f docker-compose.standalone.yml up -d
```

---

## Quick Start without Docker (Binary / Go)

### Option 1: Prebuilt Static Binary (Recommended)

Download the latest Linux `amd64` or `arm64` archive from [GitHub Releases](https://github.com/wade6716/vnstat-reporter/releases):

```bash
tar -xzf vnstat-reporter_*_linux_amd64.tar.gz
sudo install -m 0755 vnstat-reporter /usr/local/bin/vnstat-reporter
cp .env.example .env && chmod 600 .env
```

### Option 2: Build from Source

Prerequisites: **Go 1.23+** and [vnStat](https://humdi.net/vnstat/) (`vnstatd` running).

```bash
git clone https://github.com/wade6716/vnstat-reporter.git
cd vnstat-reporter
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o vnstat-reporter ./cmd/vnstat-reporter
cp .env.example .env && chmod 600 .env
```

Preview & run:

```bash
# Plain-text preview
./vnstat-reporter --dry-run

# Preview Telegram HTML format
./vnstat-reporter --dry-run --format telegram

# Preview in English for a specific date
./vnstat-reporter --dry-run --lang en --date 2026-12-01

# Preview previous complete billing cycle
./vnstat-reporter --dry-run --prev-cycle

# Send a real report once
./vnstat-reporter

# Or run the built-in timezone-aware daemon scheduler
./vnstat-reporter --daemon
```

---

## Telegram Bot Setup

1. Message [@BotFather](https://t.me/BotFather) on Telegram and send `/newbot` to get your `TELEGRAM_BOT_TOKEN`.
2. Start a conversation with your new bot (or add it to a group/channel).
3. Obtain your `TELEGRAM_CHAT_ID` (e.g. via `@userinfobot`, `@getidsbot`, or by visiting `https://api.telegram.org/bot<TOKEN>/getUpdates` after messaging the bot).
4. Set `TELEGRAM_BOT_TOKEN` and `TELEGRAM_CHAT_ID` in `.env`.
5. Optional:
   - `TELEGRAM_TOPIC_ID`: Topic/thread ID when posting to a Telegram Forum supergroup.
   - `TELEGRAM_API_BASE`: Reverse proxy URL if direct access to `api.telegram.org` is restricted.
   - `TELEGRAM_PROXY`: Local or remote HTTP/HTTPS proxy (e.g. `http://127.0.0.1:7890`).
   - `TELEGRAM_INTERACTIVE`: Enabled by default (`true`) — attaches a **Refresh** inline button below Telegram messages and, in `--daemon` / Docker mode, automatically registers the left-side command menu (`/report`, `/today`, `/yesterday`, `/prev`, `/anomaly`, `/help`) via `getUpdates` polling (only authorized `TELEGRAM_CHAT_ID` chats can trigger commands). Set to `false` on secondary hosts if multiple servers share one Bot Token.

---

## Configuration Reference

All configuration is loaded from `.env` (or environment variables). Never commit `.env` to version control.

| Variable | Default | Description |
| --- | --- | --- |
| `SERVER_NAME` | System hostname | Custom label identifying this server in reports |
| `TRAFFIC_INTERFACE` | `eth0` | Interface(s) to monitor, comma-separated (e.g. `eth0,wg0`) |
| `VNSTAT_BIN` | `vnstat` | Path to the `vnstat` executable |
| `RESET_DAY` | `1` | Monthly reset day (`1–31`, auto-clamped for shorter months) |
| `RESET_TIMEZONE` | `UTC` | IANA timezone for billing cycle boundaries and monthly reset day (e.g. `America/Toronto`, `Asia/Shanghai`) |
| `REPORT_TIMEZONE` | `RESET_TIMEZONE` | Optional IANA timezone for daily cutoffs, recent daily breakdown, `SCHEDULE_TIME`, and anomaly display (inherits `RESET_TIMEZONE` when empty) |
| `VNSTAT_TIMEZONE` | System local TZ | Override timezone used to interpret `vnstat` naive timestamps |
| `REPORT_MODE` | `today` | `today` (report up to today in `REPORT_TIMEZONE`; ideal for 23:55 schedule) or `yesterday` (`T-1`; ideal for 00:10~09:00 schedule) |
| `SEND_PREV_CYCLE_ON_RESET` | `true` | Attach previous cycle closing summary on reset day (in `RESET_TIMEZONE`) when `REPORT_MODE=today` |
| `SCHEDULE_TIME` | `00:10` | Daily trigger time(s) in `HH:MM` (in `REPORT_TIMEZONE`, falling back to `RESET_TIMEZONE`, comma-separated) for `--daemon` / Docker |
| `RUN_ON_START` | `false` | Execute one report immediately when `--daemon` starts |
| `START_VNSTATD` | `false` | Docker only: start bundled `vnstatd` inside the container |
| `MONTHLY_LIMIT` | `0` | Monthly traffic quota in `TRAFFIC_UNIT` (`0` = unlimited) |
| `BILLING_MODE` | `both` | `both` (`RX+TX`), `max` (`max(RX,TX)`), `tx` (outbound), `rx` (inbound) |
| `TRAFFIC_UNIT` | `GiB` | `GiB` (`1024^3` bytes) or `GB` (`1000^3` bytes) |
| `ALERT_THRESHOLDS` | `80,95,100` | Comma-separated usage percentage alert thresholds |
| `DAILY_SURGE_MULTIPLIER` | `3.0` | Trigger surge alert when report day >= N times cycle daily average (`0` to disable) |
| `DAILY_SURGE_MIN` | `5.0` | Minimum daily usage (in `TRAFFIC_UNIT`) required to trigger surge alert |
| `TREND_DAYS` | `7` | Number of recent days to show in the breakdown table (`0` to hide) |
| `ANOMALY_ENABLED` | `false` | Enable high-frequency anomaly monitoring in `--daemon` / Docker mode (`--check-anomaly` always runs) |
| `ANOMALY_CHECK_INTERVAL` | `5m` | Check interval in `--daemon` mode (`5m`/`10m`/`1h` or integer minutes, min `1m`) |
| `ANOMALY_WINDOW` | `15m` | Evaluation window: multiple of 5m (`5m`/`15m`/`30m`) or 1h (`1h`/`2h`); auto-falls back to `1h` if 5m data is unavailable |
| `ANOMALY_BASELINE_HOURS` | `24` | Lookback hours for rolling historical median baseline |
| `ANOMALY_MULTIPLIER` | `5.0` | Trigger alert when window traffic >= N times historical median (`0` to disable) |
| `ANOMALY_MIN_TRAFFIC` | `1.0` | Minimum window traffic (in `TRAFFIC_UNIT`) required to trigger a baseline anomaly alert |
| `ANOMALY_ABS_LIMIT` | `0` | Optional absolute per-window traffic cap in `TRAFFIC_UNIT` (`0` = disabled; triggers critical alert immediately) |
| `ANOMALY_MIN_SAMPLES` | `6` | Minimum historical window samples required before baseline multiplier check (cold-start guard) |
| `ANOMALY_CONSECUTIVE_HITS` | `1` | Consecutive anomalous checks required before alerting (`1` = immediate) |
| `ANOMALY_COOLDOWN` | `60m` | Cooldown duration suppressing duplicate alerts |
| `ANOMALY_ESCALATION_FACTOR` | `2.0` | Override cooldown if traffic reaches Nx last alert (or escalates to critical; `0` to disable) |
| `ANOMALY_NOTIFY_RECOVERY` | `true` | Send recovery notification when traffic drops below 80% of alert threshold |
| `ANOMALY_NOTIFY_CHANNELS` | `NOTIFY_CHANNELS` | Optional channel override for anomaly alerts (e.g. `email`) |
| `ANOMALY_STATE_FILE` | System temp dir | Optional state file path for cooldown/recovery persistence (`memory` for in-memory only) |
| `REPORT_LANG` | `zh` | Report language: `zh` or `en` |
| `NOTIFY_CHANNELS` | Auto-detect | Comma-separated channels: `email,telegram` (auto-enables configured channels if omitted) |
| `SMTP_SERVER` | — | SMTP host (e.g. `smtp.example.com`) |
| `SMTP_PORT` | `465` | `465` uses SSL; other ports (e.g. `587`) use STARTTLS |
| `SMTP_USER` | — | SMTP login username / sender email |
| `SMTP_PASS` | — | SMTP password or app-specific token |
| `RECEIVER_EMAIL` | — | Recipient email(s), comma-separated |
| `SMTP_FROM_NAME` | `vnStat Reporter` | Display name in email `From` header |
| `SMTP_USE_HTML` | `true` | Send rich HTML email with plain-text fallback |
| `SMTP_TIMEOUT` | `30` | SMTP socket timeout in seconds |
| `TELEGRAM_BOT_TOKEN` | — | Telegram Bot token from `@BotFather` |
| `TELEGRAM_CHAT_ID` | — | Target Telegram chat ID(s), comma-separated |
| `TELEGRAM_TOPIC_ID` | — | Optional supergroup forum topic ID (`message_thread_id`) |
| `TELEGRAM_API_BASE` | `https://api.telegram.org` | Custom Bot API base URL |
| `TELEGRAM_PROXY` | — | Optional HTTP/HTTPS proxy URL |
| `TELEGRAM_DISABLE_NOTIFICATION` | `false` | Send routine reports silently (alerts still notify) |
| `TELEGRAM_TIMEOUT` | `20` | Telegram HTTP timeout in seconds |
| `TELEGRAM_INTERACTIVE` | `true` | Attach inline Refresh button & register left-side command menu + `getUpdates` polling in `--daemon` mode |
| `RETRY_COUNT` | `3` | Retry attempts per notification delivery |
| `RETRY_DELAY` | `5` | Delay in seconds between retries |
| `LOG_FILE` | — | Optional log file path |

---

## CLI Options

```text
usage: vnstat-reporter [-h] [--version] [--env ENV] [--dry-run]
                       [--format {text,html,telegram}] [--date DATE]
                       [--prev-cycle] [--channel CHANNEL] [--lang {zh,en}]
                       [--check-anomaly] [--daemon] [-v]
```

Anomaly check commands:

```bash
# Run a diagnostic anomaly check locally (no notifications sent, state unchanged)
./vnstat-reporter --check-anomaly --dry-run

# Preview HTML email / Telegram anomaly alert format
./vnstat-reporter --check-anomaly --dry-run --format html
./vnstat-reporter --check-anomaly --dry-run --format telegram

# Run a real anomaly check and notify via email only
./vnstat-reporter --check-anomaly --channel email
```

---

## Host Cron / Systemd Deployment (Non-Docker)

### Cron

```cron
# Daily report with REPORT_MODE=yesterday (runs daily at 00:10)
10 0 * * * cd /opt/vnstat-reporter && /usr/local/bin/vnstat-reporter >> /var/log/vnstat-reporter.log 2>&1

# High-frequency anomaly detection (every 5 minutes; shares cooldown/recovery state automatically)
*/5 * * * * cd /opt/vnstat-reporter && /usr/local/bin/vnstat-reporter --check-anomaly >> /var/log/vnstat-reporter.log 2>&1
```

### Systemd Service (Daemon Mode)

`/etc/systemd/system/vnstat-reporter.service`:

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

## Versioning & Automated Releases (CI/CD)

This repository maintains version and release notes as single sources of truth:

- **Version**: `Version` in [internal/version/version.go](internal/version/version.go) (shared directly by the CLI and [cmd/release-meta/main.go](cmd/release-meta/main.go)).
- **Release Notes**: [CHANGELOG.md](CHANGELOG.md) (Keep a Changelog format, automatically parsed by `cmd/release-meta`).

### How to Cut a New Release

1. Update `Version` in `internal/version/version.go` (e.g. `"2.1.0"`).
2. Add the corresponding `## [2.1.0] - YYYY-MM-DD` section to `CHANGELOG.md`.
3. Validate locally:
   ```bash
   go run ./cmd/release-meta check
   go vet ./...
   go test -race -v ./...
   ```
4. Commit and push to `main` (or push tag `v2.1.0`).
5. **GitHub Actions** ([release.yml](.github/workflows/release.yml)) automatically:
   - Reads the version and extracts the matching release notes from `CHANGELOG.md`.
   - Runs `go vet` and the full unit test suite with `-race`.
   - Builds and publishes multi-arch (`linux/amd64`, `linux/arm64`) Docker images to `ghcr.io/wade6716/vnstat-reporter` (tags `v2.1.0`, `2.1`, `2`, `latest`; optional Docker Hub if `DOCKERHUB_USERNAME` & `DOCKERHUB_TOKEN` secrets are configured).
   - Cross-compiles static Linux `amd64` / `arm64` binary archives + `checksums.txt`, creates Git tag `v2.1.0`, and publishes the GitHub Release with notes from `CHANGELOG.md`.

---

## Development & Testing

```bash
go vet ./...
go test -race -v ./...
go run ./cmd/release-meta check
```

## Security & License

- Never commit `.env` or credentials. Bot tokens and SMTP passwords are automatically redacted from error logs.
- Licensed under the [MIT License](LICENSE).
