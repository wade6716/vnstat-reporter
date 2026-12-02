"""Unit tests for the built-in timezone scheduler and release metadata script."""

from __future__ import annotations

import importlib.util
import tempfile
import threading
import unittest
from datetime import datetime
from pathlib import Path
from zoneinfo import ZoneInfo

from vnstat_reporter import __version__
from vnstat_reporter.scheduler import compute_next_run, run_daemon

SCRIPT_PATH = Path(__file__).resolve().parent.parent / "scripts" / "release_meta.py"
_SPEC = importlib.util.spec_from_file_location("release_meta", SCRIPT_PATH)
assert _SPEC and _SPEC.loader
release_meta = importlib.util.module_from_spec(_SPEC)
_SPEC.loader.exec_module(release_meta)


class SchedulerTests(unittest.TestCase):
    def test_compute_next_run_same_day_and_next_day(self) -> None:
        tz = ZoneInfo("Asia/Shanghai")
        now_before = datetime(2026, 12, 2, 0, 5, tzinfo=tz)
        nxt = compute_next_run(now_before, ((0, 10), (12, 0)), tz)
        self.assertEqual(nxt, datetime(2026, 12, 2, 0, 10, tzinfo=tz))

        now_between = datetime(2026, 12, 2, 0, 10, tzinfo=tz)
        nxt2 = compute_next_run(now_between, ((0, 10), (12, 0)), tz)
        self.assertEqual(nxt2, datetime(2026, 12, 2, 12, 0, tzinfo=tz))

        now_after = datetime(2026, 12, 2, 23, 59, tzinfo=tz)
        nxt3 = compute_next_run(now_after, ((0, 10),), tz)
        self.assertEqual(nxt3, datetime(2026, 12, 3, 0, 10, tzinfo=tz))

    def test_daemon_run_on_start_and_graceful_stop(self) -> None:
        tz = ZoneInfo("UTC")
        stop = threading.Event()
        calls = 0

        def job() -> int:
            nonlocal calls
            calls += 1
            stop.set()
            return 0

        rc = run_daemon(
            run_once=job,
            tz=tz,
            tz_name="UTC",
            schedule_times=((23, 59),),
            run_on_start=True,
            stop_event=stop,
        )
        self.assertEqual(rc, 0)
        self.assertEqual(calls, 1)


class ReleaseMetaTests(unittest.TestCase):
    def test_repo_version_and_changelog_are_valid(self) -> None:
        version = release_meta.read_version()
        self.assertEqual(version, __version__)
        release_meta.validate_semver(version)
        notes = release_meta.extract_release_notes(version)
        self.assertIn("Added", notes)
        self.assertEqual(release_meta.main(["check", "--tag", f"v{version}"]), 0)

    def test_missing_changelog_entry_fails(self) -> None:
        with tempfile.TemporaryDirectory() as tmpdir:
            cl = Path(tmpdir) / "CHANGELOG.md"
            cl.write_text("# Changelog\n\n## [Unreleased]\n", encoding="utf-8")
            with self.assertRaises(ValueError):
                release_meta.extract_release_notes("9.9.9", changelog_file=cl)

    def test_tag_mismatch_fails(self) -> None:
        self.assertNotEqual(release_meta.main(["check", "--tag", "v0.0.0"]), 0)


if __name__ == "__main__":
    unittest.main()
