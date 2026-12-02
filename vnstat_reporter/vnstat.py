"""vnStat execution, JSON parsing, and timezone-aware traffic aggregation."""

from __future__ import annotations

import json
import subprocess
from dataclasses import dataclass
from datetime import date, datetime, timedelta, timezone, tzinfo
from typing import Any


class VnstatError(RuntimeError):
    """Raised when vnStat cannot be executed or its output cannot be parsed."""


@dataclass(frozen=True)
class TrafficBytes:
    """Raw RX and TX traffic counters in bytes."""

    rx: int = 0
    tx: int = 0

    def __add__(self, other: TrafficBytes) -> TrafficBytes:
        return TrafficBytes(rx=self.rx + other.rx, tx=self.tx + other.tx)

    @property
    def total(self) -> int:
        return self.rx + self.tx


@dataclass(frozen=True)
class InterfaceTraffic:
    """Aggregated traffic data for a single network interface."""

    interface: str
    cycle_total: TrafficBytes
    daily_records: dict[date, TrafficBytes]
    exact_single_days: dict[date, TrafficBytes]
    timezone_precision: str  # "exact", "hourly_exact", or "daily_approx"


def _run_vnstat_json(vnstat_bin: str, interface: str, timeout: int = 15) -> dict[str, Any]:
    """Execute `vnstat -i <interface> --json` and return parsed JSON."""
    cmd = [vnstat_bin, "-i", interface, "--json"]
    try:
        result = subprocess.run(
            cmd,
            capture_output=True,
            text=True,
            check=True,
            timeout=timeout,
        )
    except FileNotFoundError as exc:
        raise VnstatError(
            f"vnStat binary not found: {vnstat_bin!r}. Please install vnstat first."
        ) from exc
    except subprocess.TimeoutExpired as exc:
        raise VnstatError(f"vnStat command timed out after {timeout}s for interface {interface!r}.") from exc
    except subprocess.CalledProcessError as exc:
        stderr = (exc.stderr or exc.stdout or "").strip()
        raise VnstatError(
            f"vnStat failed for interface {interface!r} (exit code {exc.returncode}): {stderr}"
        ) from exc

    try:
        return json.loads(result.stdout)
    except json.JSONDecodeError as exc:
        raise VnstatError(f"Failed to parse vnStat JSON output for interface {interface!r}: {exc}") from exc


def _extract_interface_section(data: dict[str, Any], interface: str) -> tuple[dict[str, Any], int]:
    """Extract interface traffic dict and byte multiplier (v1=1024, v2+=1)."""
    json_version = str(data.get("jsonversion", "2"))
    multiplier = 1024 if json_version == "1" else 1

    interfaces = data.get("interfaces")
    if not interfaces or not isinstance(interfaces, list):
        raise VnstatError(f"vnStat returned no interface data for {interface!r}.")

    # Prefer exact name match, fallback to first entry (vnstat -i returns 1 item)
    selected = interfaces[0]
    for item in interfaces:
        name = item.get("name") or item.get("id")
        if name == interface:
            selected = item
            break

    traffic = selected.get("traffic")
    if not isinstance(traffic, dict):
        raise VnstatError(f"vnStat JSON missing 'traffic' section for interface {interface!r}.")

    return traffic, multiplier


def _parse_daily_records(traffic: dict[str, Any], multiplier: int) -> dict[date, TrafficBytes]:
    """Parse vnStat daily records (v1 'days' or v2 'day')."""
    raw_days = traffic.get("day")
    if raw_days is None:
        raw_days = traffic.get("days", [])

    records: dict[date, TrafficBytes] = {}
    for item in raw_days:
        d = item.get("date")
        if not isinstance(d, dict):
            continue
        try:
            rec_date = date(int(d["year"]), int(d["month"]), int(d["day"]))
        except (KeyError, TypeError, ValueError):
            continue
        rx = int(item.get("rx", 0)) * multiplier
        tx = int(item.get("tx", 0)) * multiplier
        records[rec_date] = records.get(rec_date, TrafficBytes()) + TrafficBytes(rx=rx, tx=tx)
    return records


def _parse_hourly_records(
    traffic: dict[str, Any],
    multiplier: int,
    vnstat_tz: tzinfo,
) -> list[tuple[datetime, TrafficBytes]]:
    """Parse vnStat v2 hourly records into UTC-aware timestamps."""
    raw_hours = traffic.get("hour")
    if not isinstance(raw_hours, list):
        return []

    entries: list[tuple[datetime, TrafficBytes]] = []
    for item in raw_hours:
        d = item.get("date")
        t = item.get("time")
        if not isinstance(d, dict) or not isinstance(t, dict):
            continue
        try:
            local_dt = datetime(
                int(d["year"]),
                int(d["month"]),
                int(d["day"]),
                int(t["hour"]),
                int(t.get("minute", 0)),
                tzinfo=vnstat_tz,
            )
        except (KeyError, TypeError, ValueError):
            continue
        rx = int(item.get("rx", 0)) * multiplier
        tx = int(item.get("tx", 0)) * multiplier
        entries.append((local_dt.astimezone(timezone.utc), TrafficBytes(rx=rx, tx=tx)))

    entries.sort(key=lambda pair: pair[0])
    return entries


def _offsets_match(start_date: date, end_date: date, tz_a: tzinfo, tz_b: tzinfo) -> bool:
    """Check if two timezones have identical UTC offsets across the date range."""
    probe_dates = {
        start_date,
        end_date,
        start_date + timedelta(days=(end_date - start_date).days // 2),
    }
    for d in probe_dates:
        dt_a = datetime(d.year, d.month, d.day, 12, 0, tzinfo=tz_a)
        dt_b = datetime(d.year, d.month, d.day, 12, 0, tzinfo=tz_b)
        if dt_a.utcoffset() != dt_b.utcoffset():
            return False
    return True


def _aggregate_from_hours(
    hourly_entries: list[tuple[datetime, TrafficBytes]],
    start_utc: datetime,
    end_utc: datetime,
    reset_tz: tzinfo,
) -> dict[date, TrafficBytes]:
    """Aggregate UTC hourly entries into local dates in `reset_tz`."""
    buckets: dict[date, TrafficBytes] = {}
    for dt_utc, tb in hourly_entries:
        if start_utc <= dt_utc <= end_utc:
            local_date = dt_utc.astimezone(reset_tz).date()
            buckets[local_date] = buckets.get(local_date, TrafficBytes()) + tb
    return buckets


def _day_covered_by_hours(
    target_day: date,
    hourly_entries: list[tuple[datetime, TrafficBytes]],
    reset_tz: tzinfo,
    now_utc: datetime,
) -> bool:
    """Return True if hourly data covers the entire elapsed portion of `target_day`."""
    if not hourly_entries:
        return False
    earliest_utc = hourly_entries[0][0]
    latest_utc = hourly_entries[-1][0]

    day_start_utc = datetime(target_day.year, target_day.month, target_day.day, 0, 0, tzinfo=reset_tz).astimezone(
        timezone.utc
    )
    day_end_utc = datetime(
        target_day.year, target_day.month, target_day.day, 23, 59, 59, tzinfo=reset_tz
    ).astimezone(timezone.utc)

    # Allow 1-hour tolerance on the latest bucket because vnStat writes completed/current hour slots
    effective_end_utc = min(day_end_utc, now_utc)
    if effective_end_utc < day_start_utc:
        return False

    return earliest_utc <= day_start_utc and latest_utc + timedelta(hours=1) >= effective_end_utc


def aggregate_interface_traffic(
    data: dict[str, Any],
    interface: str,
    start_date: date,
    end_date: date,
    reset_tz: tzinfo,
    vnstat_tz: tzinfo,
    now_utc: datetime | None = None,
) -> InterfaceTraffic:
    """Aggregate traffic from parsed vnStat JSON with timezone awareness."""
    traffic, multiplier = _extract_interface_section(data, interface)
    day_records = _parse_daily_records(traffic, multiplier)
    hourly_entries = _parse_hourly_records(traffic, multiplier, vnstat_tz)
    current_utc = now_utc or datetime.now(timezone.utc)

    # Fast path: server timezone matches reset timezone
    if _offsets_match(start_date, end_date, reset_tz, vnstat_tz):
        filtered = {d: tb for d, tb in day_records.items() if start_date <= d <= end_date}
        total = sum(filtered.values(), TrafficBytes())
        return InterfaceTraffic(
            interface=interface,
            cycle_total=total,
            daily_records=filtered,
            exact_single_days={},
            timezone_precision="exact",
        )

    # Cross-timezone path: prefer hourly data if it covers the entire requested range
    range_start_utc = datetime(
        start_date.year, start_date.month, start_date.day, 0, 0, tzinfo=reset_tz
    ).astimezone(timezone.utc)
    range_end_utc = datetime(
        end_date.year, end_date.month, end_date.day, 23, 59, 59, tzinfo=reset_tz
    ).astimezone(timezone.utc)

    effective_range_end_utc = min(range_end_utc, current_utc)

    if hourly_entries:
        earliest_utc = hourly_entries[0][0]
        latest_utc = hourly_entries[-1][0]
        earliest_day_in_reset_tz = earliest_utc.astimezone(reset_tz).date()
        has_older_days = any(d < earliest_day_in_reset_tz for d in day_records)

        range_start_covered = earliest_utc <= range_start_utc or (
            not has_older_days and earliest_day_in_reset_tz >= start_date
        )
        range_end_covered = latest_utc + timedelta(hours=1) >= effective_range_end_utc

        if range_start_covered and range_end_covered and effective_range_end_utc >= range_start_utc:
            hourly_daily = _aggregate_from_hours(hourly_entries, range_start_utc, range_end_utc, reset_tz)
            total = sum(hourly_daily.values(), TrafficBytes())
            return InterfaceTraffic(
                interface=interface,
                cycle_total=total,
                daily_records=hourly_daily,
                exact_single_days=hourly_daily,
                timezone_precision="hourly_exact",
            )

    # Fallback: use daily records for the cycle sum (no double counting),
    # and compute timezone-exact single-day records for recent days covered by hourly data.
    filtered = {d: tb for d, tb in day_records.items() if start_date <= d <= end_date}
    total = sum(filtered.values(), TrafficBytes())

    exact_single_days: dict[date, TrafficBytes] = {}
    for candidate in (end_date, end_date - timedelta(days=1)):
        if candidate < start_date:
            continue
        if _day_covered_by_hours(candidate, hourly_entries, reset_tz, current_utc):
            c_start = datetime(candidate.year, candidate.month, candidate.day, 0, 0, tzinfo=reset_tz).astimezone(
                timezone.utc
            )
            c_end = datetime(
                candidate.year, candidate.month, candidate.day, 23, 59, 59, tzinfo=reset_tz
            ).astimezone(timezone.utc)
            day_buckets = _aggregate_from_hours(hourly_entries, c_start, c_end, reset_tz)
            exact_single_days[candidate] = day_buckets.get(candidate, TrafficBytes())

    return InterfaceTraffic(
        interface=interface,
        cycle_total=total,
        daily_records=filtered,
        exact_single_days=exact_single_days,
        timezone_precision="daily_approx",
    )


def fetch_raw_interfaces(
    vnstat_bin: str,
    interfaces: tuple[str, ...],
) -> dict[str, dict[str, Any]]:
    """Run vnStat once per interface and return parsed raw JSON dicts."""
    return {iface: _run_vnstat_json(vnstat_bin, iface) for iface in interfaces}


def aggregate_raw_interfaces(
    raw_by_iface: dict[str, dict[str, Any]],
    interfaces: tuple[str, ...],
    start_date: date,
    end_date: date,
    reset_tz: tzinfo,
    vnstat_tz: tzinfo,
    now_utc: datetime | None = None,
) -> list[InterfaceTraffic]:
    """Aggregate traffic for multiple interfaces from pre-fetched vnStat JSON."""
    return [
        aggregate_interface_traffic(
            data=raw_by_iface[iface],
            interface=iface,
            start_date=start_date,
            end_date=end_date,
            reset_tz=reset_tz,
            vnstat_tz=vnstat_tz,
            now_utc=now_utc,
        )
        for iface in interfaces
    ]


def fetch_interfaces_traffic(
    vnstat_bin: str,
    interfaces: tuple[str, ...],
    start_date: date,
    end_date: date,
    reset_tz: tzinfo,
    vnstat_tz: tzinfo,
    now_utc: datetime | None = None,
) -> list[InterfaceTraffic]:
    """Fetch and aggregate traffic for one or more interfaces."""
    raw_by_iface = fetch_raw_interfaces(vnstat_bin, interfaces)
    return aggregate_raw_interfaces(
        raw_by_iface=raw_by_iface,
        interfaces=interfaces,
        start_date=start_date,
        end_date=end_date,
        reset_tz=reset_tz,
        vnstat_tz=vnstat_tz,
        now_utc=now_utc,
    )
