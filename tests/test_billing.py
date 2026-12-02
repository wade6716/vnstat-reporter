"""Unit tests for timezone-aware billing cycle calculations."""

from __future__ import annotations

import unittest
from datetime import date, datetime, timedelta, timezone
from zoneinfo import ZoneInfo

from vnstat_reporter.billing import (
    clamp_date,
    get_billing_cycle,
    get_previous_billing_cycle,
    resolve_report_date,
)


class BillingCycleTests(unittest.TestCase):
    def test_clamp_date_feb_non_leap_and_leap(self) -> None:
        self.assertEqual(clamp_date(2025, 2, 31), date(2025, 2, 28))
        self.assertEqual(clamp_date(2024, 2, 31), date(2024, 2, 29))
        self.assertEqual(clamp_date(2025, 4, 31), date(2025, 4, 30))
        self.assertEqual(clamp_date(2025, 3, 31), date(2025, 3, 31))

    def test_standard_reset_day_before_and_after(self) -> None:
        c1 = get_billing_cycle(date(2026, 12, 22), reset_day=22)
        self.assertEqual(c1.start_date, date(2026, 12, 22))
        self.assertEqual(c1.end_date, date(2027, 1, 21))
        self.assertTrue(c1.is_reset_day)
        self.assertFalse(c1.is_closing_day)
        self.assertEqual(c1.elapsed_days, 1)
        self.assertEqual(c1.total_days, 31)
        self.assertEqual(c1.remaining_days, 30)

        c2 = get_billing_cycle(date(2026, 12, 21), reset_day=22)
        self.assertEqual(c2.start_date, date(2026, 11, 22))
        self.assertEqual(c2.end_date, date(2026, 12, 21))
        self.assertFalse(c2.is_reset_day)
        self.assertTrue(c2.is_closing_day)
        self.assertEqual(c2.elapsed_days, 30)
        self.assertEqual(c2.remaining_days, 0)

    def test_reset_day_31_contiguous_across_entire_year(self) -> None:
        """Verify zero gaps and zero overlaps for reset_day=31 across leap and non-leap years."""
        for year in (2024, 2025):
            cur = date(year, 1, 1)
            end = date(year, 12, 31)
            while cur <= end:
                cycle = get_billing_cycle(cur, reset_day=31)
                self.assertLessEqual(cycle.start_date, cur)
                self.assertGreaterEqual(cycle.end_date, cur)
                prev_cycle = get_previous_billing_cycle(cycle)
                self.assertEqual(prev_cycle.end_date + timedelta(days=1), cycle.start_date)
                cur += timedelta(days=1)

    def test_reset_day_31_february_boundary(self) -> None:
        # 2025 is non-leap: Feb has 28 days
        c_before = get_billing_cycle(date(2025, 2, 27), reset_day=31)
        self.assertEqual(c_before.start_date, date(2025, 1, 31))
        self.assertEqual(c_before.end_date, date(2025, 2, 27))
        self.assertTrue(c_before.is_closing_day)

        c_on = get_billing_cycle(date(2025, 2, 28), reset_day=31)
        self.assertEqual(c_on.start_date, date(2025, 2, 28))
        self.assertEqual(c_on.end_date, date(2025, 3, 30))
        self.assertTrue(c_on.is_reset_day)

    def test_resolve_report_date_respects_timezone(self) -> None:
        # 2026-12-21 17:00 UTC is 2026-12-22 01:00 Asia/Shanghai and 2026-12-21 09:00 America/Los_Angeles
        utc_now = datetime(2026, 12, 21, 17, 0, tzinfo=timezone.utc)

        shanghai_now = utc_now.astimezone(ZoneInfo("Asia/Shanghai"))
        la_now = utc_now.astimezone(ZoneInfo("America/Los_Angeles"))

        self.assertEqual(resolve_report_date(shanghai_now, "today"), date(2026, 12, 22))
        self.assertEqual(resolve_report_date(shanghai_now, "yesterday"), date(2026, 12, 21))
        self.assertEqual(resolve_report_date(la_now, "today"), date(2026, 12, 21))
        self.assertEqual(resolve_report_date(la_now, "yesterday"), date(2026, 12, 20))


if __name__ == "__main__":
    unittest.main()
