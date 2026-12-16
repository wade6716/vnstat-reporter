# Changelog

All notable changes to **vnStat Reporter** will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [2.3.0] - 2026-12-16

### Added
- **Interactive Telegram Refresh Button (`inline_keyboard`)**: Traffic reports and anomaly notifications sent to Telegram now attach an inline **Refresh** (`🔄 刷新`) button (plus quick **Today Live** / **Anomaly** shortcut buttons) controlled by `TELEGRAM_INTERACTIVE` (enabled by default). Clicking the button updates the message in place via `editMessageText` with live `vnStat` data and displays an updated timestamp footer (`⏱ Updated`).
- **Telegram Left-Side Command Menu (`setMyCommands` + `setChatMenuButton`)**: In `--daemon` / Docker mode, the bot automatically registers the interactive popup menu on the left of the input box (`/report`, `/today`, `/yesterday`, `/prev`, `/anomaly`, `/help`) and polls `getUpdates` with strict `TELEGRAM_CHAT_ID` allowlist authorization, graceful `409 Conflict` backoff, and read-only anomaly diagnostics that do not mutate background cooldown/hit state.

## [2.2.0] - 2026-12-14

### Added
- **Decoupled Report Timezone (`REPORT_TIMEZONE`)**: Added optional `REPORT_TIMEZONE` configuration (defaults to `RESET_TIMEZONE` when unset or blank for 100% backward compatibility). `RESET_TIMEZONE` strictly governs monthly billing cycle boundaries, cycle totals, `IsResetDay()`, and reset-day closing summaries, while `REPORT_TIMEZONE` governs daily cutoffs (`ReportDay`), day-over-day comparison, recent daily breakdown tables, `--daemon` `SCHEDULE_TIME`, report `GeneratedAt`, and anomaly alert display windows.
- **Dual-Timezone Report Output**: Text, HTML Email, and Telegram HTML reports now render both `Reset Timezone` and `Report Timezone` whenever they differ, while preserving the compact single-timezone layout when identical.

### Fixed
- **Multi-Day `ExactSingleDays` in `daily_approx` Mode**: Removed the 2-day hardcoding (`endDate` and `endDate - 1`) in `vnstat` and `analytics`; all covered days in `hourlyEntries` across the requested `TREND_DAYS` window now receive timezone-exact hourly aggregations in `ExactSingleDays`, eliminating cross-timezone traffic drops or mismatches on day 3+ in recent daily breakdown tables.
- **`HourlyDays` Directive in Tips & Docs**: Corrected invalid `HourlyHours 48` / `HourlyHours 800` references in report notes (`formatter.go`) and documentation (`README.md`, `README_zh.md`) to valid `vnStat 2.x` directives (`HourlyDays 4` default / `HourlyDays 35` for full-cycle hourly precision).

## [2.1.0] - 2026-12-08

### Added
- **Real-Time Traffic Anomaly Detection & Alerting**: Added high-frequency traffic anomaly monitoring in `--daemon` mode (`ANOMALY_ENABLED`, `ANOMALY_CHECK_INTERVAL`, default every `5m`) and single-run `--check-anomaly` CLI support (for Cron and `--dry-run` diagnostics).
- **Dual-Granularity Sliding Windows**: Parses vnStat v2 `fiveminute` buckets alongside `hour`/`hours` (v1/v2) to evaluate configurable `ANOMALY_WINDOW` durations (5-minute multiples such as `5m`/`15m`/`30m`, or hourly `1h`/`2h`), with automatic hourly fallback when 5-minute data is unavailable and immediate in-progress window detection.
- **Rolling Median Baseline & False-Positive Guards**: Detects spikes against the rolling historical median over `ANOMALY_BASELINE_HOURS` (default `24h`), combined with `ANOMALY_MULTIPLIER`, minimum traffic floor (`ANOMALY_MIN_TRAFFIC`), optional absolute hard cap (`ANOMALY_ABS_LIMIT`), cold-start sample protection (`ANOMALY_MIN_SAMPLES`), consecutive hit confirmation (`ANOMALY_CONSECUTIVE_HITS`), and stale-data protection.
- **Cooldown, Escalation & Recovery Notifications**: Added a stateful incident tracker with atomic JSON persistence (`ANOMALY_STATE_FILE`), cooldown deduplication (`ANOMALY_COOLDOWN`), severity/traffic escalation override (`ANOMALY_ESCALATION_FACTOR`), 80% hysteresis anti-flap guard, and automatic recovery alerts (`ANOMALY_NOTIFY_RECOVERY`).
- **Dedicated Bilingual Alert & Recovery Templates**: Added Plain Text, responsive HTML Email, and Telegram HTML anomaly/recovery formatters (showing window traffic, average Mbps/MBps rate, median/mean/P90 baseline, per-interface share, recent window trend table, and billing cycle quota impact), plus independent channel routing via `ANOMALY_NOTIFY_CHANNELS`.

## [2.0.1] - 2026-12-02

### Improved
- **Ultra-Light Alpine Docker Image**: Switched the Docker runtime base image from `debian:bookworm-slim` to `alpine:3.21` and extracted only `vnstat` + `vnstatd` (omitting `vnstati` and its ~22 MB `libgd`/X11/AVIF dependencies), cutting compressed image size by ~78% (from ~35.3 MB down to **~7.9 MB**) while keeping full host-mount and standalone `vnstatd` compatibility.
- **CI Polish**: Disabled unnecessary Go module cache lookup in GitHub Actions for zero-dependency builds (removes missing `go.sum` cache warning).

## [2.0.0] - 2026-12-02

### Changed
- **Full Golang Refactor**: Rewrote the entire codebase from Python to zero-dependency Go (standard library + embedded IANA `time/tzdata`) while preserving 100% feature, `.env`, CLI, formatting, billing cycle, and Docker Compose compatibility.
- **Multi-Stage Docker Image**: Switched `Dockerfile` to native `$BUILDPLATFORM` Go cross-compilation into a lightweight `debian:bookworm-slim` runtime image with `vnstat`, significantly reducing image size, memory footprint, and multi-arch build time.
- **GitHub Actions CI/CD**: Migrated CI and Release workflows from Python/`uv` to Go (`go vet`, `go test -race`, `cmd/release-meta`, cross-compiled `linux/amd64` & `linux/arm64` static binaries + `checksums.txt`, and multi-arch GHCR/Docker Hub images).

## [1.0.1] - 2026-12-02

### Improved
- Added bilingual (Chinese + English) comments and detailed descriptions for all environment variables and sections in `.env.example`.

## [1.0.0] - 2026-12-02

### Added
- **Timezone-Aware Billing Cycle**: Configurable `RESET_DAY` (`1–31`) and `RESET_TIMEZONE` (any IANA timezone) with automatic month-end clamping (no crashes or gaps on 29/30/31 in February or 30-day months).
- **Cross-Timezone Hourly Precision**: Uses `vnStat` hourly buckets when covered for exact cross-timezone reset & daily boundaries, with safe non-overlapping fallback to daily records.
- **Telegram Bot Channel**: Added Telegram Bot notification support (`TELEGRAM_BOT_TOKEN`, `TELEGRAM_CHAT_ID`, supergroup `TELEGRAM_TOPIC_ID`, custom `TELEGRAM_API_BASE`, HTTP/HTTPS proxy, auto-splitting, and alert sound override).
- **Rich Email Reports**: Upgraded SMTP delivery with responsive HTML email + plain-text fallback, SSL/STARTTLS, multi-recipient support, socket timeout, and automatic retries.
- **Quota, Billing Modes & Alerts**: Added `MONTHLY_LIMIT`, `BILLING_MODE` (`both`, `max`, `tx`, `rx`), `TRAFFIC_UNIT` (`GiB`/`GB`), remaining daily budget, end-of-cycle usage projection, threshold alerts (`80,95,100%`), daily surge anomaly detection, and recent N-day trend tables.
- **Reset-Day Closing Summary**: Added `REPORT_MODE` (`today`/`yesterday`) and automatic previous-cycle closing summary on reset day (`SEND_PREV_CYCLE_ON_RESET`).
- **Multi-Interface & CLI Tooling**: Added multi-interface aggregation, `SERVER_NAME` tagging, bilingual report output (`zh`/`en`), `--dry-run`, `--format`, `--date`, `--prev-cycle`, `--channel`, and `--daemon`.
- **Built-In Timezone Scheduler & Docker Compose**: Added `--daemon` mode (`SCHEDULE_TIME` in `RESET_TIMEZONE`), multi-arch `Dockerfile`, `docker-compose.yml` (host vnStat mount), and `docker-compose.standalone.yml` (bundled `vnstatd`).
- **GitHub Actions CI/CD**: Automated Python test matrix, Docker build smoke test, multi-arch GHCR image publishing, and automatic GitHub Releases driven by `__version__` and `CHANGELOG.md`.

[Unreleased]: https://github.com/wade6716/vnstat-reporter/compare/v2.3.0...HEAD
[2.3.0]: https://github.com/wade6716/vnstat-reporter/compare/v2.2.0...v2.3.0
[2.2.0]: https://github.com/wade6716/vnstat-reporter/compare/v2.1.0...v2.2.0
[2.1.0]: https://github.com/wade6716/vnstat-reporter/compare/v2.0.1...v2.1.0
[2.0.1]: https://github.com/wade6716/vnstat-reporter/compare/v2.0.0...v2.0.1
[2.0.0]: https://github.com/wade6716/vnstat-reporter/compare/v1.0.1...v2.0.0
[1.0.1]: https://github.com/wade6716/vnstat-reporter/compare/v1.0.0...v1.0.1
[1.0.0]: https://github.com/wade6716/vnstat-reporter/releases/tag/v1.0.0
