"""Command-line entrypoint for vnStat Reporter."""

from __future__ import annotations

import argparse
import logging
import sys
from dataclasses import replace
from datetime import date, datetime, timezone
from pathlib import Path

from . import __version__
from .analytics import build_prev_cycle_summary, build_report
from .billing import get_billing_cycle, get_previous_billing_cycle, resolve_report_date
from .config import Config, ConfigError, VALID_CHANNELS, VALID_LANGS, load_config
from .formatter import format_html_email, format_plain_text, format_subject, format_telegram_html
from .notifiers import NotificationError, dispatch_notifications
from .scheduler import run_daemon
from .vnstat import VnstatError, aggregate_raw_interfaces, fetch_raw_interfaces

logger = logging.getLogger("vnstat_reporter")


def _configure_logging(verbose: bool, log_file: str | None) -> None:
    level = logging.DEBUG if verbose else logging.INFO
    handlers: list[logging.Handler] = [logging.StreamHandler(sys.stderr)]
    if log_file:
        log_path = Path(log_file)
        log_path.parent.mkdir(parents=True, exist_ok=True)
        handlers.append(logging.FileHandler(log_path, encoding="utf-8"))

    logging.basicConfig(
        level=level,
        format="%(asctime)s [%(levelname)s] %(name)s: %(message)s",
        handlers=handlers,
        force=True,
    )


def _parse_date_arg(value: str) -> date:
    try:
        return date.fromisoformat(value)
    except ValueError as exc:
        raise argparse.ArgumentTypeError(f"Invalid date format (expected YYYY-MM-DD): {value!r}") from exc


def _parse_channels_arg(raw_values: list[str] | None) -> list[str] | None:
    if not raw_values:
        return None
    channels: list[str] = []
    for raw in raw_values:
        for item in raw.split(","):
            ch = item.strip().lower()
            if ch and ch not in channels:
                channels.append(ch)
    return channels


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        prog="vnstat-reporter",
        description="Timezone-aware server network traffic daily report and billing cycle monitor built on vnStat.",
    )
    parser.add_argument("--version", action="version", version=f"%(prog)s {__version__}")
    parser.add_argument("--env", type=Path, default=None, help="Path to custom .env file.")
    parser.add_argument(
        "--dry-run",
        action="store_true",
        help="Print the formatted report to stdout without sending any notifications.",
    )
    parser.add_argument(
        "--format",
        choices=("text", "html", "telegram"),
        default="text",
        help="Preview output format when using --dry-run (default: text).",
    )
    parser.add_argument(
        "--date",
        type=_parse_date_arg,
        default=None,
        help="Override report cutoff date in YYYY-MM-DD (interpreted in RESET_TIMEZONE).",
    )
    parser.add_argument(
        "--prev-cycle",
        action="store_true",
        help="Generate a closing report for the previous complete billing cycle.",
    )
    parser.add_argument(
        "--channel",
        action="append",
        default=None,
        help=f"Override notification channel(s) ({', '.join(VALID_CHANNELS)}; comma-separated or repeatable).",
    )
    parser.add_argument(
        "--lang",
        choices=VALID_LANGS,
        default=None,
        help="Override report language (zh or en).",
    )
    parser.add_argument(
        "--daemon",
        action="store_true",
        help="Run continuously using the built-in timezone-aware scheduler (SCHEDULE_TIME in RESET_TIMEZONE).",
    )
    parser.add_argument("-v", "--verbose", action="store_true", help="Enable verbose debug logging.")
    return parser


def _execute_once(
    config: Config,
    active_channels: list[str],
    *,
    lang: str,
    dry_run: bool,
    output_format: str,
    override_date: date | None,
    prev_cycle_flag: bool,
) -> int:
    now_utc = datetime.now(timezone.utc)
    now_in_reset_tz = now_utc.astimezone(config.reset_tz)
    report_date = resolve_report_date(now_in_reset_tz, config.report_mode, override_date=override_date)

    current_cycle = get_billing_cycle(report_date, config.reset_day)
    if prev_cycle_flag:
        target_cycle = get_previous_billing_cycle(current_cycle)
        effective_mode = "prev_cycle"
    else:
        target_cycle = current_cycle
        effective_mode = config.report_mode

    logger.debug(
        "Resolved cycle=%s~%s (cutoff=%s, tz=%s, mode=%s)",
        target_cycle.start_date,
        target_cycle.end_date,
        target_cycle.reference_date,
        config.reset_timezone_name,
        effective_mode,
    )

    try:
        raw_by_iface = fetch_raw_interfaces(config.vnstat_bin, config.interfaces)
        iface_results = aggregate_raw_interfaces(
            raw_by_iface=raw_by_iface,
            interfaces=config.interfaces,
            start_date=target_cycle.start_date,
            end_date=target_cycle.reference_date,
            reset_tz=config.reset_tz,
            vnstat_tz=config.vnstat_tz,
            now_utc=now_utc,
        )

        prev_cycle_summary = None
        if not prev_cycle_flag and config.send_prev_cycle_on_reset and target_cycle.is_reset_day:
            prev_cycle = get_previous_billing_cycle(target_cycle)
            prev_iface_results = aggregate_raw_interfaces(
                raw_by_iface=raw_by_iface,
                interfaces=config.interfaces,
                start_date=prev_cycle.start_date,
                end_date=prev_cycle.end_date,
                reset_tz=config.reset_tz,
                vnstat_tz=config.vnstat_tz,
                now_utc=now_utc,
            )
            prev_cycle_summary = build_prev_cycle_summary(prev_cycle, prev_iface_results, config)
    except VnstatError as exc:
        logger.error("Failed to read traffic from vnStat: %s", exc)
        return 1

    report = build_report(
        config=config,
        cycle=target_cycle,
        iface_results=iface_results,
        generated_at=now_in_reset_tz,
        report_mode=effective_mode,
        prev_cycle_summary=prev_cycle_summary,
    )

    if dry_run:
        if output_format == "html":
            print(format_html_email(report, lang))
        elif output_format == "telegram":
            print(format_telegram_html(report, lang))
        else:
            print(f"Subject: {format_subject(report, lang)}\n")
            print(format_plain_text(report, lang))
        return 0

    try:
        effective_cfg = replace(config, report_lang=lang) if lang != config.report_lang else config
        dispatch_notifications(effective_cfg, report, active_channels)
    except NotificationError as exc:
        logger.error("Notification delivery failed: %s", exc)
        return 1

    return 0


def run(argv: list[str] | None = None) -> int:
    parser = build_parser()
    args = parser.parse_args(argv)

    try:
        config = load_config(env_path=args.env, require_channel=False)
    except ConfigError as exc:
        print(f"Configuration error: {exc}", file=sys.stderr)
        return 2

    _configure_logging(verbose=args.verbose, log_file=config.log_file)

    lang = args.lang or config.report_lang
    selected_channels = _parse_channels_arg(args.channel)
    active_channels: list[str] = []

    if not args.dry_run:
        try:
            active_channels = config.validate_channels(selected_channels)
        except ConfigError as exc:
            logger.error("Configuration error: %s", exc)
            return 2

    def _run_job() -> int:
        return _execute_once(
            config=config,
            active_channels=active_channels,
            lang=lang,
            dry_run=args.dry_run,
            output_format=args.format,
            override_date=args.date,
            prev_cycle_flag=args.prev_cycle,
        )

    if args.daemon:
        return run_daemon(
            run_once=_run_job,
            tz=config.reset_tz,
            tz_name=config.reset_timezone_name,
            schedule_times=config.schedule_times,
            run_on_start=config.run_on_start,
        )

    return _run_job()


def main() -> None:
    sys.exit(run())


if __name__ == "__main__":
    main()
