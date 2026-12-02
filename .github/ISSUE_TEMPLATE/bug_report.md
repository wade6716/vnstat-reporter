---
name: Bug Report
about: Report a bug or unexpected behavior in vnStat Reporter
title: "[Bug]: "
labels: bug
---

## Describe the bug
A clear and concise description of what the bug is.

## Environment
- OS & architecture (e.g. Ubuntu 24.04 x86_64 / Debian 12 arm64):
- Deployment method (Docker Compose / Standalone Docker / Binary / Source):
- vnStat version (`vnstat --version`):
- vnStat Reporter version (`vnstat-reporter --version`):

## Configuration (REDACT ALL SECRETS!)
Paste non-sensitive `.env` keys (`RESET_DAY`, `RESET_TIMEZONE`, `BILLING_MODE`, `REPORT_MODE`, etc.):

```env
RESET_DAY=
RESET_TIMEZONE=
BILLING_MODE=
REPORT_MODE=
```

## Steps to reproduce / Logs
Please attach `--dry-run -v` output or container logs (ensure passwords/tokens are redacted).
