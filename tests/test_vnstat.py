"""Unit tests for vnStat JSON parsing and timezone-aware aggregation."""

from __future__ import annotations

import unittest
from datetime import date, datetime, timezone
from zoneinfo import ZoneInfo

from vnstat_reporter.vnstat import TrafficBytes, VnstatError, aggregate_interface_traffic

GIB = 1024**3


class VnstatAggregationTests(unittest.TestCase):
    def test_vnstat_v2_same_timezone(self) -> None:
        payload = {
            "jsonversion": "2",
            "interfaces": [
                {
                    "name": "eth0",
                    "traffic": {
                        "day": [
                            {"date": {"year": 2026, "month": 11, "day": 21}, "rx": 1 * GIB, "tx": 2 * GIB},
                            {"date": {"year": 2026, "month": 11, "day": 22}, "rx": 3 * GIB, "tx": 4 * GIB},
                            {"date": {"year": 2026, "month": 11, "day": 23}, "rx": 5 * GIB, "tx": 6 * GIB},
                        ]
                    },
                }
            ],
        }
        res = aggregate_interface_traffic(
            data=payload,
            interface="eth0",
            start_date=date(2026, 11, 22),
            end_date=date(2026, 11, 23),
            reset_tz=ZoneInfo("UTC"),
            vnstat_tz=ZoneInfo("UTC"),
        )
        self.assertEqual(res.timezone_precision, "exact")
        self.assertEqual(res.cycle_total, TrafficBytes(rx=8 * GIB, tx=10 * GIB))
        self.assertEqual(len(res.daily_records), 2)

    def test_vnstat_v1_kib_multiplier(self) -> None:
        payload = {
            "jsonversion": "1",
            "interfaces": [
                {
                    "id": "eth0",
                    "traffic": {
                        "days": [
                            {"date": {"year": 2026, "month": 12, "day": 1}, "rx": 1024, "tx": 2048},
                        ]
                    },
                }
            ],
        }
        res = aggregate_interface_traffic(
            data=payload,
            interface="eth0",
            start_date=date(2026, 12, 1),
            end_date=date(2026, 12, 1),
            reset_tz=ZoneInfo("UTC"),
            vnstat_tz=ZoneInfo("UTC"),
        )
        self.assertEqual(res.cycle_total, TrafficBytes(rx=1024 * 1024, tx=2048 * 1024))

    def test_cross_timezone_hourly_exact_on_reset_day(self) -> None:
        """Server is UTC, reset timezone is Asia/Shanghai (UTC+8).

        Current time: 2026-12-21 17:30 UTC == 2026-12-22 01:30 Asia/Shanghai.
        Traffic at 15:00 UTC belongs to 2026-12-21 23:00 CST (previous cycle).
        Traffic at 16:00 UTC and 17:00 UTC belong to 2026-12-22 00:00 & 01:00 CST (new cycle!).
        """
        payload = {
            "jsonversion": "2",
            "interfaces": [
                {
                    "name": "eth0",
                    "traffic": {
                        "day": [
                            {"date": {"year": 2026, "month": 12, "day": 21}, "rx": 10 * GIB, "tx": 10 * GIB},
                        ],
                        "hour": [
                            {"date": {"year": 2026, "month": 12, "day": 21}, "time": {"hour": 15, "minute": 0}, "rx": 7 * GIB, "tx": 7 * GIB},
                            {"date": {"year": 2026, "month": 12, "day": 21}, "time": {"hour": 16, "minute": 0}, "rx": 1 * GIB, "tx": 2 * GIB},
                            {"date": {"year": 2026, "month": 12, "day": 21}, "time": {"hour": 17, "minute": 0}, "rx": 2 * GIB, "tx": 1 * GIB},
                        ],
                    },
                }
            ],
        }
        now_utc = datetime(2026, 12, 21, 17, 30, tzinfo=timezone.utc)
        res = aggregate_interface_traffic(
            data=payload,
            interface="eth0",
            start_date=date(2026, 12, 22),
            end_date=date(2026, 12, 22),
            reset_tz=ZoneInfo("Asia/Shanghai"),
            vnstat_tz=ZoneInfo("UTC"),
            now_utc=now_utc,
        )
        self.assertEqual(res.timezone_precision, "hourly_exact")
        self.assertEqual(res.cycle_total, TrafficBytes(rx=3 * GIB, tx=3 * GIB))
        self.assertEqual(res.daily_records[date(2026, 12, 22)], TrafficBytes(rx=3 * GIB, tx=3 * GIB))

    def test_cross_timezone_fallback_with_exact_single_day(self) -> None:
        """Multi-day cycle beyond hourly retention falls back to daily without double counting,
        while still providing exact single-day stats for recent days covered by hourly data.
        """
        # Build 48 hours of UTC data covering Dec 20 00:00 UTC .. Dec 21 23:00 UTC
        hours = []
        for day in (20, 21):
            for h in range(24):
                hours.append(
                    {
                        "date": {"year": 2026, "month": 12, "day": day},
                        "time": {"hour": h, "minute": 0},
                        "rx": 100,
                        "tx": 200,
                    }
                )
        payload = {
            "jsonversion": "2",
            "interfaces": [
                {
                    "name": "eth0",
                    "traffic": {
                        "day": [
                            {"date": {"year": 2026, "month": 12, "day": 10}, "rx": 1000, "tx": 2000},
                            {"date": {"year": 2026, "month": 12, "day": 21}, "rx": 2400, "tx": 4800},
                        ],
                        "hour": hours,
                    },
                }
            ],
        }
        now_utc = datetime(2026, 12, 21, 18, 30, tzinfo=timezone.utc)  # 2026-12-22 02:30 CST
        res = aggregate_interface_traffic(
            data=payload,
            interface="eth0",
            start_date=date(2026, 12, 10),
            end_date=date(2026, 12, 22),
            reset_tz=ZoneInfo("Asia/Shanghai"),
            vnstat_tz=ZoneInfo("UTC"),
            now_utc=now_utc,
        )
        self.assertEqual(res.timezone_precision, "daily_approx")
        self.assertEqual(res.cycle_total, TrafficBytes(rx=3400, tx=6800))
        # Single-day Dec 22 in CST (Dec 21 16:00..23:00 UTC = 8 hourly buckets in mock, wait: up to 23:00 UTC)
        self.assertIn(date(2026, 12, 22), res.exact_single_days)
        self.assertIn(date(2026, 12, 21), res.exact_single_days)
        # Dec 21 in CST is Dec 20 16:00 UTC .. Dec 21 15:00 UTC -> exactly 24 hours
        self.assertEqual(res.exact_single_days[date(2026, 12, 21)], TrafficBytes(rx=2400, tx=4800))

    def test_empty_interfaces_raises(self) -> None:
        with self.assertRaises(VnstatError):
            aggregate_interface_traffic(
                data={"jsonversion": "2", "interfaces": []},
                interface="eth0",
                start_date=date(2026, 12, 1),
                end_date=date(2026, 12, 1),
                reset_tz=ZoneInfo("UTC"),
                vnstat_tz=ZoneInfo("UTC"),
            )


if __name__ == "__main__":
    unittest.main()
