"""Timezone-aware billing cycle calculation."""

from __future__ import annotations

import calendar
from dataclasses import dataclass
from datetime import date, datetime, timedelta


def _add_months(year: int, month: int, delta_months: int) -> tuple[int, int]:
    total = (year * 12 + (month - 1)) + delta_months
    new_year, new_month_idx = divmod(total, 12)
    return new_year, new_month_idx + 1


def clamp_date(year: int, month: int, day: int) -> date:
    """Create a date clamping day to the last valid day of the given month."""
    last_day = calendar.monthrange(year, month)[1]
    return date(year, month, min(day, last_day))


@dataclass(frozen=True)
class BillingCycle:
    """Represents a monthly traffic billing cycle."""

    start_date: date
    end_date: date
    reference_date: date
    reset_day: int

    @property
    def total_days(self) -> int:
        return (self.end_date - self.start_date).days + 1

    @property
    def elapsed_days(self) -> int:
        days = (self.reference_date - self.start_date).days + 1
        return max(1, min(days, self.total_days))

    @property
    def remaining_days(self) -> int:
        return max(0, (self.end_date - self.reference_date).days)

    @property
    def is_reset_day(self) -> bool:
        return self.reference_date == self.start_date

    @property
    def is_closing_day(self) -> bool:
        return self.reference_date == self.end_date


def resolve_report_date(
    now_in_reset_tz: datetime,
    report_mode: str,
    override_date: date | None = None,
) -> date:
    """Determine the target report cutoff date in the reset timezone."""
    if override_date is not None:
        return override_date
    today = now_in_reset_tz.date()
    if report_mode == "yesterday":
        return today - timedelta(days=1)
    return today


def get_billing_cycle(reference_date: date, reset_day: int) -> BillingCycle:
    """Compute the active billing cycle containing `reference_date`.

    If `reset_day` exceeds the number of days in a month (e.g. 31 in February),
    it is automatically clamped to the last day of that month while keeping
    consecutive cycles contiguous with zero gaps or overlaps.
    """
    if not 1 <= reset_day <= 31:
        raise ValueError(f"reset_day must be between 1 and 31, got {reset_day}")

    this_month_reset = clamp_date(reference_date.year, reference_date.month, reset_day)

    if reference_date >= this_month_reset:
        start_date = this_month_reset
        next_year, next_month = _add_months(reference_date.year, reference_date.month, 1)
        next_reset = clamp_date(next_year, next_month, reset_day)
        end_date = next_reset - timedelta(days=1)
    else:
        prev_year, prev_month = _add_months(reference_date.year, reference_date.month, -1)
        start_date = clamp_date(prev_year, prev_month, reset_day)
        end_date = this_month_reset - timedelta(days=1)

    return BillingCycle(
        start_date=start_date,
        end_date=end_date,
        reference_date=reference_date,
        reset_day=reset_day,
    )


def get_previous_billing_cycle(cycle: BillingCycle) -> BillingCycle:
    """Compute the complete billing cycle immediately preceding `cycle`."""
    prev_end = cycle.start_date - timedelta(days=1)
    return get_billing_cycle(prev_end, cycle.reset_day)
