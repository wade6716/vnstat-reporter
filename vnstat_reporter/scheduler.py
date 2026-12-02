"""Built-in timezone-aware daemon scheduler for container and standalone use."""

from __future__ import annotations

import logging
import signal
import threading
from datetime import datetime, timedelta, timezone
from typing import Callable
from zoneinfo import ZoneInfo

logger = logging.getLogger(__name__)


def compute_next_run(
    now_in_tz: datetime,
    schedule_times: tuple[tuple[int, int], ...],
    tz: ZoneInfo,
) -> datetime:
    """Compute the earliest future scheduled datetime strictly after `now_in_tz`."""
    if not schedule_times:
        raise ValueError("schedule_times must not be empty.")

    candidates: list[datetime] = []
    base_date = now_in_tz.date()
    for day_offset in (0, 1, 2):
        target_day = base_date + timedelta(days=day_offset)
        for hour, minute in schedule_times:
            dt = datetime(target_day.year, target_day.month, target_day.day, hour, minute, 0, tzinfo=tz)
            if dt.timestamp() > now_in_tz.timestamp():
                candidates.append(dt)

    return min(candidates, key=lambda dt: dt.timestamp())


def _format_duration(seconds: float) -> str:
    total_sec = max(0, int(round(seconds)))
    hours, rem = divmod(total_sec, 3600)
    minutes, secs = divmod(rem, 60)
    if hours > 0:
        return f"{hours}h {minutes}m {secs}s"
    if minutes > 0:
        return f"{minutes}m {secs}s"
    return f"{secs}s"


def run_daemon(
    run_once: Callable[[], int],
    tz: ZoneInfo,
    tz_name: str,
    schedule_times: tuple[tuple[int, int], ...],
    run_on_start: bool = False,
    stop_event: threading.Event | None = None,
) -> int:
    """Run `run_once` daily at `schedule_times` in `tz` until SIGTERM/SIGINT."""
    event = stop_event or threading.Event()

    def _handle_signal(signum: int, _frame: object) -> None:
        logger.info("Received signal %d; shutting down scheduler gracefully...", signum)
        event.set()

    if threading.current_thread() is threading.main_thread():
        signal.signal(signal.SIGTERM, _handle_signal)
        signal.signal(signal.SIGINT, _handle_signal)

    times_desc = ", ".join(f"{h:02d}:{m:02d}" for h, m in schedule_times)
    logger.info("Scheduler started (timezone=%s, schedule=%s, run_on_start=%s).", tz_name, times_desc, run_on_start)

    if run_on_start and not event.is_set():
        logger.info("RUN_ON_START is enabled; executing initial report now...")
        rc = run_once()
        if rc != 0:
            logger.warning("Initial report exited with code %d; scheduler will continue.", rc)

    while not event.is_set():
        now_in_tz = datetime.now(timezone.utc).astimezone(tz)
        next_run = compute_next_run(now_in_tz, schedule_times, tz)
        wait_seconds = max(0.0, next_run.timestamp() - now_in_tz.timestamp())
        logger.info(
            "Next report scheduled at %s (in %s).",
            next_run.strftime("%Y-%m-%d %H:%M:%S %Z"),
            _format_duration(wait_seconds),
        )
        if event.wait(timeout=wait_seconds):
            break

        logger.info("Triggering scheduled report...")
        rc = run_once()
        if rc != 0:
            logger.error("Scheduled report failed with exit code %d; waiting for next cycle.", rc)

    logger.info("Scheduler stopped.")
    return 0
