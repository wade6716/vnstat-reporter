"""Unit tests for SMTP & Telegram notifiers and CLI workflow."""

from __future__ import annotations

import io
import json
import os
import tempfile
import unittest
from contextlib import redirect_stdout
from datetime import date, datetime
from pathlib import Path
from unittest.mock import MagicMock, patch
from zoneinfo import ZoneInfo

from vnstat_reporter.analytics import build_report
from vnstat_reporter.billing import get_billing_cycle
from vnstat_reporter.cli import run as cli_run
from vnstat_reporter.config import Config, EmailConfig, TelegramConfig
from vnstat_reporter.notifiers import (
    NotificationError,
    _split_telegram_message,
    send_email_report,
    send_telegram_report,
)
from vnstat_reporter.vnstat import InterfaceTraffic, TrafficBytes

GIB = 1024**3


def _sample_report(status_usage_gib: int = 10):
    tz = ZoneInfo("UTC")
    cfg = Config(
        server_name="test-node",
        interfaces=("eth0",),
        vnstat_bin="vnstat",
        reset_day=1,
        reset_timezone_name="UTC",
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
        report_lang="en",
        notify_channels=("email", "telegram"),
        email=EmailConfig("smtp.example.com", 465, "bot@example.com", "super-secret-pass", ("a@example.com", "b@example.com")),
        telegram=TelegramConfig("123456:SECRET_TOKEN_XYZ", ("1001", "1002"), topic_id=42, disable_notification=True),
    )
    cycle = get_billing_cycle(date(2026, 12, 5), reset_day=1)
    per_day = (status_usage_gib * GIB) // 5
    daily_records = {date(2026, 12, d): TrafficBytes(rx=per_day, tx=0) for d in range(1, 6)}
    iface = InterfaceTraffic(
        interface="eth0",
        cycle_total=TrafficBytes(rx=status_usage_gib * GIB, tx=0),
        daily_records=daily_records,
        exact_single_days={},
        timezone_precision="exact",
    )
    report = build_report(cfg, cycle, [iface], datetime(2026, 12, 5, 12, 0, tzinfo=tz), "today")
    return cfg, report


class NotifierTests(unittest.TestCase):
    def test_telegram_split_long_message(self) -> None:
        long_text = "\n".join(f"line {i:04d} " + "x" * 50 for i in range(120))
        chunks = _split_telegram_message(long_text, max_len=1000)
        self.assertGreater(len(chunks), 1)
        for chunk in chunks:
            self.assertLessEqual(len(chunk), 1000)
        self.assertEqual("".join(chunks), long_text)

    @patch("vnstat_reporter.notifiers.urllib.request.build_opener")
    def test_telegram_send_payload_and_silent_override_on_alert(self, mock_build_opener: MagicMock) -> None:
        captured_payloads = []

        def fake_open(req, timeout=20):
            captured_payloads.append(json.loads(req.data.decode("utf-8")))
            resp = MagicMock()
            resp.__enter__.return_value.read.return_value = b'{"ok": true, "result": {"message_id": 1}}'
            return resp

        opener = MagicMock()
        opener.open.side_effect = fake_open
        mock_build_opener.return_value = opener

        # Normal report -> silent respected
        cfg, report_ok = _sample_report(status_usage_gib=10)
        send_telegram_report(cfg.telegram, report_ok, lang="en", retries=1, retry_delay=0)
        self.assertEqual(len(captured_payloads), 2)
        self.assertEqual(captured_payloads[0]["chat_id"], "1001")
        self.assertEqual(captured_payloads[0]["message_thread_id"], 42)
        self.assertTrue(captured_payloads[0]["disable_notification"])

        # Alert report (90% > 80%) -> silent overridden to False!
        captured_payloads.clear()
        cfg, report_warn = _sample_report(status_usage_gib=90)
        send_telegram_report(cfg.telegram, report_warn, lang="en", retries=1, retry_delay=0)
        self.assertFalse(captured_payloads[0]["disable_notification"])

    @patch("vnstat_reporter.notifiers.urllib.request.build_opener")
    def test_telegram_redacts_token_in_error(self, mock_build_opener: MagicMock) -> None:
        cfg, report = _sample_report()
        opener = MagicMock()
        opener.open.side_effect = RuntimeError(f"Failed calling https://api.telegram.org/bot{cfg.telegram.bot_token}/sendMessage")
        mock_build_opener.return_value = opener

        with self.assertRaises(NotificationError) as ctx:
            send_telegram_report(cfg.telegram, report, lang="en", retries=1, retry_delay=0)
        self.assertNotIn("SECRET_TOKEN_XYZ", str(ctx.exception))
        self.assertIn("***", str(ctx.exception))

    @patch("vnstat_reporter.notifiers.smtplib.SMTP_SSL")
    def test_email_ssl_and_retry(self, mock_smtp_ssl: MagicMock) -> None:
        cfg, report = _sample_report()
        server_inst = MagicMock()
        mock_smtp_ssl.return_value.__enter__.return_value = server_inst
        # Fail first attempt, succeed on second
        server_inst.send_message.side_effect = [OSError("transient error"), None]

        send_email_report(cfg.email, report, lang="en", retries=2, retry_delay=0)
        self.assertEqual(server_inst.send_message.call_count, 2)

    @patch("vnstat_reporter.cli.fetch_raw_interfaces")
    def test_cli_dry_run_formats(self, mock_fetch: MagicMock) -> None:
        mock_fetch.return_value = {
            "eth0": {
                "jsonversion": "2",
                "interfaces": [
                    {
                        "name": "eth0",
                        "traffic": {
                            "day": [
                                {"date": {"year": 2026, "month": 12, "day": 1}, "rx": 12 * GIB, "tx": 8 * GIB},
                                {"date": {"year": 2026, "month": 12, "day": 2}, "rx": 15 * GIB, "tx": 5 * GIB},
                            ]
                        },
                    }
                ],
            }
        }
        with tempfile.TemporaryDirectory() as tmpdir:
            env_file = Path(tmpdir) / ".env"
            env_file.write_text(
                "SERVER_NAME=demo-box\n"
                "TRAFFIC_INTERFACE=eth0\n"
                "RESET_DAY=1\n"
                "RESET_TIMEZONE=Asia/Shanghai\n"
                "VNSTAT_TIMEZONE=Asia/Shanghai\n"
                "MONTHLY_LIMIT=200\n",
                encoding="utf-8",
            )
            for fmt in ("text", "html", "telegram"):
                buf = io.StringIO()
                with redirect_stdout(buf):
                    rc = cli_run(
                        [
                            "--env",
                            str(env_file),
                            "--dry-run",
                            "--format",
                            fmt,
                            "--date",
                            "2026-12-02",
                        ]
                    )
                self.assertEqual(rc, 0)
                output = buf.getvalue()
                self.assertIn("demo-box", output)
                self.assertIn("40.00", output)


if __name__ == "__main__":
    unittest.main()
