"""Configuration loading and validation for vnStat Reporter."""

from __future__ import annotations

import os
import socket
from dataclasses import dataclass, field
from datetime import datetime, tzinfo
from pathlib import Path
from zoneinfo import ZoneInfo, ZoneInfoNotFoundError

from dotenv import load_dotenv

VALID_BILLING_MODES = ("both", "max", "tx", "rx")
VALID_UNITS = ("GiB", "GB")
VALID_REPORT_MODES = ("today", "yesterday")
VALID_LANGS = ("zh", "en")
VALID_CHANNELS = ("email", "telegram")


class ConfigError(ValueError):
    """Raised when configuration is invalid or incomplete."""


def _parse_bool(value: str | None, default: bool) -> bool:
    if value is None or value.strip() == "":
        return default
    normalized = value.strip().lower()
    if normalized in ("1", "true", "yes", "on"):
        return True
    if normalized in ("0", "false", "no", "off"):
        return False
    raise ConfigError(f"Invalid boolean value: {value!r}")


def _parse_int(value: str | None, default: int, name: str) -> int:
    if value is None or value.strip() == "":
        return default
    try:
        return int(value.strip())
    except ValueError as exc:
        raise ConfigError(f"{name} must be an integer, got: {value!r}") from exc


def _parse_optional_int(value: str | None, name: str) -> int | None:
    if value is None or value.strip() == "":
        return None
    try:
        return int(value.strip())
    except ValueError as exc:
        raise ConfigError(f"{name} must be an integer, got: {value!r}") from exc


def _parse_float(value: str | None, default: float, name: str) -> float:
    if value is None or value.strip() == "":
        return default
    try:
        return float(value.strip())
    except ValueError as exc:
        raise ConfigError(f"{name} must be a number, got: {value!r}") from exc


def _parse_csv(value: str | None) -> list[str]:
    if not value:
        return []
    return [item.strip() for item in value.split(",") if item.strip()]


def _load_zoneinfo(name: str, env_name: str) -> ZoneInfo:
    try:
        return ZoneInfo(name)
    except ZoneInfoNotFoundError as exc:
        raise ConfigError(
            f"Invalid timezone for {env_name}: {name!r}. "
            "Use an IANA timezone name such as 'UTC', 'Asia/Shanghai', or 'America/Los_Angeles'."
        ) from exc


def get_system_timezone() -> tzinfo:
    """Return the system's current local timezone."""
    tz = datetime.now().astimezone().tzinfo
    return tz if tz is not None else ZoneInfo("UTC")


def _parse_schedule_times(value: str | None) -> tuple[tuple[int, int], ...]:
    raw_items = _parse_csv(value)
    if not raw_items:
        return ((0, 10),)
    parsed: list[tuple[int, int]] = []
    for item in raw_items:
        parts = item.split(":")
        if len(parts) != 2:
            raise ConfigError(f"SCHEDULE_TIME entries must use HH:MM format, got: {item!r}")
        try:
            hour, minute = int(parts[0]), int(parts[1])
        except ValueError as exc:
            raise ConfigError(f"SCHEDULE_TIME entries must use HH:MM format, got: {item!r}") from exc
        if not (0 <= hour <= 23 and 0 <= minute <= 59):
            raise ConfigError(f"SCHEDULE_TIME out of range (00:00-23:59), got: {item!r}")
        parsed.append((hour, minute))
    return tuple(sorted(set(parsed)))


@dataclass(frozen=True)
class EmailConfig:
    server: str
    port: int
    user: str
    password: str
    receivers: tuple[str, ...]
    from_name: str = "vnStat Reporter"
    use_html: bool = True
    timeout: int = 30

    def is_configured(self) -> bool:
        return bool(self.server and self.user and self.password and self.receivers)


@dataclass(frozen=True)
class TelegramConfig:
    bot_token: str
    chat_ids: tuple[str, ...]
    topic_id: int | None = None
    api_base: str = "https://api.telegram.org"
    proxy: str | None = None
    disable_notification: bool = False
    timeout: int = 20

    def is_configured(self) -> bool:
        return bool(self.bot_token and self.chat_ids)


@dataclass(frozen=True)
class Config:
    server_name: str
    interfaces: tuple[str, ...]
    vnstat_bin: str

    reset_day: int
    reset_timezone_name: str
    reset_tz: ZoneInfo
    vnstat_tz: tzinfo
    report_mode: str
    send_prev_cycle_on_reset: bool

    monthly_limit: float
    billing_mode: str
    traffic_unit: str
    alert_thresholds: tuple[float, ...]
    daily_surge_multiplier: float
    daily_surge_min: float
    trend_days: int
    report_lang: str

    notify_channels: tuple[str, ...]
    email: EmailConfig
    telegram: TelegramConfig

    retry_count: int = 3
    retry_delay: float = 5.0
    log_file: str | None = None
    schedule_times: tuple[tuple[int, int], ...] = ((0, 10),)
    run_on_start: bool = False
    extra_env_source: Path | None = field(default=None, repr=False)

    @property
    def unit_divisor(self) -> int:
        return 1024**3 if self.traffic_unit == "GiB" else 1000**3

    def validate_channels(self, selected_channels: list[str] | None = None) -> list[str]:
        """Validate and return active notification channels."""
        channels = selected_channels if selected_channels is not None else list(self.notify_channels)
        if not channels:
            raise ConfigError(
                "No notification channels configured. "
                "Please configure Email (SMTP_*) or Telegram (TELEGRAM_*) in your .env file."
            )
        for ch in channels:
            if ch not in VALID_CHANNELS:
                raise ConfigError(f"Unsupported notification channel: {ch!r}. Choose from {VALID_CHANNELS}.")
            if ch == "email" and not self.email.is_configured():
                raise ConfigError(
                    "Email channel is enabled but SMTP_SERVER, SMTP_USER, SMTP_PASS, or RECEIVER_EMAIL is missing."
                )
            if ch == "telegram" and not self.telegram.is_configured():
                raise ConfigError(
                    "Telegram channel is enabled but TELEGRAM_BOT_TOKEN or TELEGRAM_CHAT_ID is missing."
                )
        return channels


def load_config(env_path: Path | None = None, *, require_channel: bool = False) -> Config:
    """Load configuration from `.env` file and process environment variables."""
    if env_path is not None:
        load_dotenv(env_path, override=True)
    else:
        default_env = Path(__file__).resolve().parent.parent / ".env"
        if default_env.exists():
            load_dotenv(default_env, override=False)
            env_path = default_env

    server_name = (os.getenv("SERVER_NAME") or "").strip() or socket.gethostname()
    interfaces = tuple(_parse_csv(os.getenv("TRAFFIC_INTERFACE", "eth0")))
    if not interfaces:
        raise ConfigError("TRAFFIC_INTERFACE must specify at least one network interface.")
    vnstat_bin = (os.getenv("VNSTAT_BIN") or "vnstat").strip()

    reset_day = _parse_int(os.getenv("RESET_DAY"), 1, "RESET_DAY")
    if not 1 <= reset_day <= 31:
        raise ConfigError(f"RESET_DAY must be between 1 and 31, got: {reset_day}")

    reset_tz_name = (os.getenv("RESET_TIMEZONE") or os.getenv("TIMEZONE") or "UTC").strip()
    reset_tz = _load_zoneinfo(reset_tz_name, "RESET_TIMEZONE")

    vnstat_tz_name = (os.getenv("VNSTAT_TIMEZONE") or "").strip()
    vnstat_tz: tzinfo = _load_zoneinfo(vnstat_tz_name, "VNSTAT_TIMEZONE") if vnstat_tz_name else get_system_timezone()

    report_mode = (os.getenv("REPORT_MODE") or "today").strip().lower()
    if report_mode not in VALID_REPORT_MODES:
        raise ConfigError(f"REPORT_MODE must be one of {VALID_REPORT_MODES}, got: {report_mode!r}")

    send_prev_cycle_on_reset = _parse_bool(os.getenv("SEND_PREV_CYCLE_ON_RESET"), True)

    # Support MONTHLY_LIMIT and legacy/alias MONTHLY_LIMIT_GIB
    limit_raw = os.getenv("MONTHLY_LIMIT")
    if limit_raw is None or limit_raw.strip() == "":
        limit_raw = os.getenv("MONTHLY_LIMIT_GIB")
    monthly_limit = _parse_float(limit_raw, 0.0, "MONTHLY_LIMIT")
    if monthly_limit < 0:
        raise ConfigError(f"MONTHLY_LIMIT cannot be negative, got: {monthly_limit}")

    billing_mode = (os.getenv("BILLING_MODE") or "both").strip().lower()
    if billing_mode not in VALID_BILLING_MODES:
        raise ConfigError(f"BILLING_MODE must be one of {VALID_BILLING_MODES}, got: {billing_mode!r}")

    traffic_unit_raw = (os.getenv("TRAFFIC_UNIT") or "GiB").strip()
    traffic_unit_map = {"gib": "GiB", "gb": "GB"}
    traffic_unit = traffic_unit_map.get(traffic_unit_raw.lower(), traffic_unit_raw)
    if traffic_unit not in VALID_UNITS:
        raise ConfigError(f"TRAFFIC_UNIT must be one of {VALID_UNITS}, got: {traffic_unit_raw!r}")

    thresholds_raw = _parse_csv(os.getenv("ALERT_THRESHOLDS", "80,95,100"))
    thresholds: list[float] = []
    for item in thresholds_raw:
        val = _parse_float(item, 0.0, "ALERT_THRESHOLDS")
        if val <= 0:
            raise ConfigError(f"ALERT_THRESHOLDS values must be positive, got: {val}")
        thresholds.append(val)
    thresholds.sort()

    daily_surge_multiplier = _parse_float(os.getenv("DAILY_SURGE_MULTIPLIER"), 3.0, "DAILY_SURGE_MULTIPLIER")
    if daily_surge_multiplier < 0:
        raise ConfigError("DAILY_SURGE_MULTIPLIER cannot be negative.")

    daily_surge_min = _parse_float(os.getenv("DAILY_SURGE_MIN"), 5.0, "DAILY_SURGE_MIN")
    if daily_surge_min < 0:
        raise ConfigError("DAILY_SURGE_MIN cannot be negative.")

    trend_days = _parse_int(os.getenv("TREND_DAYS"), 7, "TREND_DAYS")
    if trend_days < 0:
        raise ConfigError("TREND_DAYS cannot be negative.")

    report_lang = (os.getenv("REPORT_LANG") or "zh").strip().lower()
    if report_lang not in VALID_LANGS:
        raise ConfigError(f"REPORT_LANG must be one of {VALID_LANGS}, got: {report_lang!r}")

    email_cfg = EmailConfig(
        server=(os.getenv("SMTP_SERVER") or "").strip(),
        port=_parse_int(os.getenv("SMTP_PORT"), 465, "SMTP_PORT"),
        user=(os.getenv("SMTP_USER") or "").strip(),
        password=(os.getenv("SMTP_PASS") or "").strip(),
        receivers=tuple(_parse_csv(os.getenv("RECEIVER_EMAIL"))),
        from_name=(os.getenv("SMTP_FROM_NAME") or "vnStat Reporter").strip(),
        use_html=_parse_bool(os.getenv("SMTP_USE_HTML"), True),
        timeout=_parse_int(os.getenv("SMTP_TIMEOUT"), 30, "SMTP_TIMEOUT"),
    )

    tg_api_base = (os.getenv("TELEGRAM_API_BASE") or "https://api.telegram.org").strip().rstrip("/")
    tg_proxy = (os.getenv("TELEGRAM_PROXY") or "").strip() or None
    telegram_cfg = TelegramConfig(
        bot_token=(os.getenv("TELEGRAM_BOT_TOKEN") or "").strip(),
        chat_ids=tuple(_parse_csv(os.getenv("TELEGRAM_CHAT_ID"))),
        topic_id=_parse_optional_int(os.getenv("TELEGRAM_TOPIC_ID"), "TELEGRAM_TOPIC_ID"),
        api_base=tg_api_base,
        proxy=tg_proxy,
        disable_notification=_parse_bool(os.getenv("TELEGRAM_DISABLE_NOTIFICATION"), False),
        timeout=_parse_int(os.getenv("TELEGRAM_TIMEOUT"), 20, "TELEGRAM_TIMEOUT"),
    )

    channels_raw = _parse_csv(os.getenv("NOTIFY_CHANNELS"))
    if channels_raw:
        notify_channels = tuple(ch.lower() for ch in channels_raw)
    else:
        auto_channels: list[str] = []
        if email_cfg.is_configured():
            auto_channels.append("email")
        if telegram_cfg.is_configured():
            auto_channels.append("telegram")
        notify_channels = tuple(auto_channels)

    retry_count = max(1, _parse_int(os.getenv("RETRY_COUNT"), 3, "RETRY_COUNT"))
    retry_delay = max(0.0, _parse_float(os.getenv("RETRY_DELAY"), 5.0, "RETRY_DELAY"))
    log_file = (os.getenv("LOG_FILE") or "").strip() or None
    schedule_times = _parse_schedule_times(os.getenv("SCHEDULE_TIME"))
    run_on_start = _parse_bool(os.getenv("RUN_ON_START"), False)

    config = Config(
        server_name=server_name,
        interfaces=interfaces,
        vnstat_bin=vnstat_bin,
        reset_day=reset_day,
        reset_timezone_name=reset_tz_name,
        reset_tz=reset_tz,
        vnstat_tz=vnstat_tz,
        report_mode=report_mode,
        send_prev_cycle_on_reset=send_prev_cycle_on_reset,
        monthly_limit=monthly_limit,
        billing_mode=billing_mode,
        traffic_unit=traffic_unit,
        alert_thresholds=tuple(thresholds),
        daily_surge_multiplier=daily_surge_multiplier,
        daily_surge_min=daily_surge_min,
        trend_days=trend_days,
        report_lang=report_lang,
        notify_channels=notify_channels,
        email=email_cfg,
        telegram=telegram_cfg,
        retry_count=retry_count,
        retry_delay=retry_delay,
        log_file=log_file,
        schedule_times=schedule_times,
        run_on_start=run_on_start,
        extra_env_source=env_path,
    )

    if require_channel:
        config.validate_channels()

    return config
