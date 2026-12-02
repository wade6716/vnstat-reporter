"""Unit tests for analytics, alerts, and report formatters."""

from __future__ import annotations

import unittest
from datetime import date, datetime
from zoneinfo import ZoneInfo

from vnstat_reporter.analytics import (
    billable_bytes,
    build_prev_cycle_summary,
    build_report,
)
from vnstat_reporter.billing import get_billing_cycle, get_previous_billing_cycle
from vnstat_reporter.config import Config, EmailConfig, TelegramConfig
from vnstat_reporter.formatter import (
    format_html_email,
    format_plain_text,
    format_subject,
    format_telegram_html,
)
from vnstat_reporter.vnstat import InterfaceTraffic, TrafficBytes

GIB = 1024**3


def _make_config(**overrides) -> Config:
    tz = ZoneInfo("Asia/Shanghai")
    defaults = dict(
        server_name="edge-hk-01",
        interfaces=("eth0",),
        vnstat_bin="vnstat",
        reset_day=1,
        reset_timezone_name="Asia/Shanghai",
        reset_tz=tz,
        vnstat_tz=tz,
        report_mode="today",
        send_prev_cycle_on_reset=True,
        monthly_limit=100.0,
        billing_mode="both",
        traffic_unit="GiB",
        alert_thresholds=(80.0, 95.0, 100.0),
        daily_surge_multiplier=3.0,
        daily_surge_min=5.0,
        trend_days=7,
        report_lang="zh",
        notify_channels=("email",),
        email=EmailConfig("", 465, "", "", ()),
        telegram=TelegramConfig("", ()),
    )
    defaults.update(overrides)
    return Config(**defaults)


class AnalyticsAndFormatterTests(unittest.TestCase):
    def test_billing_modes(self) -> None:
        tb = TrafficBytes(rx=30, tx=70)
        self.assertEqual(billable_bytes(tb, "both"), 100)
        self.assertEqual(billable_bytes(tb, "max"), 70)
        self.assertEqual(billable_bytes(tb, "tx"), 70)
        self.assertEqual(billable_bytes(tb, "rx"), 30)

    def test_quota_alerts_and_surge_detection(self) -> None:
        cfg = _make_config(monthly_limit=100.0, alert_thresholds=(80.0, 95.0, 100.0))
        cycle = get_billing_cycle(date(2026, 12, 10), reset_day=1)
        daily = {
            date(2026, 12, 1): TrafficBytes(rx=2 * GIB, tx=2 * GIB),
            date(2026, 12, 2): TrafficBytes(rx=2 * GIB, tx=2 * GIB),
            date(2026, 12, 9): TrafficBytes(rx=3 * GIB, tx=3 * GIB),
            date(2026, 12, 10): TrafficBytes(rx=40 * GIB, tx=40 * GIB),  # huge spike + pushes over 95%
        }
        total = sum(daily.values(), TrafficBytes())
        iface = InterfaceTraffic(
            interface="eth0",
            cycle_total=total,
            daily_records=daily,
            exact_single_days={},
            timezone_precision="exact",
        )
        gen = datetime(2026, 12, 10, 23, 55, tzinfo=cfg.reset_tz)
        report = build_report(cfg, cycle, [iface], gen, "today")

        self.assertAlmostEqual(report.cycle_billable, 94.0)
        codes = {a.code for a in report.alerts}
        self.assertIn("quota_threshold", codes)
        self.assertIn("daily_surge", codes)
        self.assertEqual(report.status_level, "warning")  # 94% is >=80 and <95

        # Exceed 95% -> critical
        daily[date(2026, 12, 10)] = TrafficBytes(rx=45 * GIB, tx=45 * GIB)  # total 104 GiB
        iface2 = InterfaceTraffic("eth0", sum(daily.values(), TrafficBytes()), daily, {}, "exact")
        report2 = build_report(cfg, cycle, [iface2], gen, "today")
        self.assertEqual(report2.status_level, "critical")
        self.assertEqual(report2.remaining_quota, 0.0)

    def test_formatters_bilingual_and_html_escaping(self) -> None:
        cfg = _make_config(
            server_name="<script>prod&01</script>",
            interfaces=("eth0", "wg0"),
            monthly_limit=500.0,
        )
        cycle = get_billing_cycle(date(2026, 12, 1), reset_day=1)
        prev_cycle = get_previous_billing_cycle(cycle)

        iface1 = InterfaceTraffic(
            interface="eth0",
            cycle_total=TrafficBytes(rx=10 * GIB, tx=20 * GIB),
            daily_records={date(2026, 12, 1): TrafficBytes(rx=10 * GIB, tx=20 * GIB)},
            exact_single_days={},
            timezone_precision="daily_approx",
        )
        iface2 = InterfaceTraffic(
            interface="wg0",
            cycle_total=TrafficBytes(rx=5 * GIB, tx=5 * GIB),
            daily_records={date(2026, 12, 1): TrafficBytes(rx=5 * GIB, tx=5 * GIB)},
            exact_single_days={},
            timezone_precision="exact",
        )
        prev_summary = build_prev_cycle_summary(prev_cycle, [iface1], cfg)
        gen = datetime(2026, 12, 1, 9, 0, tzinfo=cfg.reset_tz)
        report = build_report(cfg, cycle, [iface1, iface2], gen, "today", prev_cycle_summary=prev_summary)

        for lang in ("zh", "en"):
            subj = format_subject(report, lang)
            plain = format_plain_text(report, lang)
            html_out = format_html_email(report, lang)
            tg_out = format_telegram_html(report, lang)

            self.assertIn("40.00", plain)
            self.assertIn("eth0", plain)
            self.assertIn("wg0", plain)
            self.assertIn("2026-11-01", plain)  # previous cycle summary attached
            self.assertTrue(len(subj) > 10)

            # Verify HTML injection is escaped in HTML email and Telegram HTML
            self.assertNotIn("<script>", html_out)
            self.assertIn("&lt;script&gt;prod&amp;01&lt;/script&gt;", html_out)
            self.assertNotIn("<script>", tg_out)
            self.assertIn("&lt;script&gt;prod&amp;01&lt;/script&gt;", tg_out)


if __name__ == "__main__":
    unittest.main()
