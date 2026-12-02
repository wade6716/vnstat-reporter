"""Traffic metrics calculation, quota forecasting, and anomaly detection."""

from __future__ import annotations

from dataclasses import dataclass
from datetime import date, datetime, timedelta

from .billing import BillingCycle
from .config import Config
from .vnstat import InterfaceTraffic, TrafficBytes


def billable_bytes(tb: TrafficBytes, billing_mode: str) -> int:
    """Calculate billable bytes according to provider billing mode."""
    if billing_mode == "both":
        return tb.rx + tb.tx
    if billing_mode == "max":
        return max(tb.rx, tb.tx)
    if billing_mode == "tx":
        return tb.tx
    if billing_mode == "rx":
        return tb.rx
    raise ValueError(f"Unsupported billing_mode: {billing_mode!r}")


def bytes_to_unit(value: int, divisor: int) -> float:
    return value / divisor


@dataclass(frozen=True)
class AlertItem:
    level: str  # "warning" or "critical"
    code: str  # "quota_threshold" or "daily_surge"
    message_zh: str
    message_en: str


@dataclass(frozen=True)
class DailySummary:
    day: date
    rx: float
    tx: float
    billable: float


@dataclass(frozen=True)
class InterfaceSummary:
    interface: str
    rx: float
    tx: float
    billable: float


@dataclass(frozen=True)
class PrevCycleSummary:
    cycle: BillingCycle
    rx: float
    tx: float
    total: float
    billable: float
    usage_pct: float | None


@dataclass(frozen=True)
class TrafficReport:
    server_name: str
    interfaces: tuple[str, ...]
    cycle: BillingCycle
    reset_timezone_name: str
    generated_at: datetime
    report_mode: str  # "today", "yesterday", "prev_cycle"
    billing_mode: str
    traffic_unit: str
    unit_divisor: int

    cycle_rx: float
    cycle_tx: float
    cycle_total: float
    cycle_billable: float

    report_day_rx: float
    report_day_tx: float
    report_day_billable: float
    prev_day_billable: float | None
    day_over_day_pct: float | None

    daily_avg: float
    monthly_limit: float
    usage_pct: float | None
    remaining_quota: float | None
    daily_budget_remaining: float | None
    projected_total: float
    projected_pct: float | None

    alerts: tuple[AlertItem, ...]
    status_level: str  # "ok", "warning", "critical"
    recent_days: tuple[DailySummary, ...]
    interface_summaries: tuple[InterfaceSummary, ...]
    timezone_precision: str  # "exact", "hourly_exact", "daily_approx"
    prev_cycle_summary: PrevCycleSummary | None = None


def _combine_precision(precisions: list[str]) -> str:
    if any(p == "daily_approx" for p in precisions):
        return "daily_approx"
    if any(p == "hourly_exact" for p in precisions):
        return "hourly_exact"
    return "exact"


def build_prev_cycle_summary(
    prev_cycle: BillingCycle,
    iface_results: list[InterfaceTraffic],
    config: Config,
) -> PrevCycleSummary:
    """Build a compact closing summary for the previous billing cycle."""
    divisor = config.unit_divisor
    total_tb = sum((item.cycle_total for item in iface_results), TrafficBytes())
    rx = bytes_to_unit(total_tb.rx, divisor)
    tx = bytes_to_unit(total_tb.tx, divisor)
    total = bytes_to_unit(total_tb.total, divisor)
    billable = bytes_to_unit(billable_bytes(total_tb, config.billing_mode), divisor)
    usage_pct = (billable / config.monthly_limit * 100.0) if config.monthly_limit > 0 else None

    return PrevCycleSummary(
        cycle=prev_cycle,
        rx=rx,
        tx=tx,
        total=total,
        billable=billable,
        usage_pct=usage_pct,
    )


def build_report(
    config: Config,
    cycle: BillingCycle,
    iface_results: list[InterfaceTraffic],
    generated_at: datetime,
    report_mode: str,
    prev_cycle_summary: PrevCycleSummary | None = None,
) -> TrafficReport:
    """Compute all metrics, trends, forecasts, and alerts for a traffic report."""
    divisor = config.unit_divisor
    mode = config.billing_mode

    # Aggregate cycle totals across all interfaces
    total_tb = sum((item.cycle_total for item in iface_results), TrafficBytes())
    cycle_rx = bytes_to_unit(total_tb.rx, divisor)
    cycle_tx = bytes_to_unit(total_tb.tx, divisor)
    cycle_total = bytes_to_unit(total_tb.total, divisor)
    cycle_billable = bytes_to_unit(billable_bytes(total_tb, mode), divisor)

    # Per-interface summaries
    interface_summaries = tuple(
        InterfaceSummary(
            interface=item.interface,
            rx=bytes_to_unit(item.cycle_total.rx, divisor),
            tx=bytes_to_unit(item.cycle_total.tx, divisor),
            billable=bytes_to_unit(billable_bytes(item.cycle_total, mode), divisor),
        )
        for item in iface_results
    )

    # Merge daily records across interfaces
    merged_daily: dict[date, TrafficBytes] = {}
    for item in iface_results:
        for d, tb in item.daily_records.items():
            merged_daily[d] = merged_daily.get(d, TrafficBytes()) + tb

    # Merge timezone-exact single-day overrides when available
    merged_exact_single: dict[date, TrafficBytes] = {}
    all_have_exact_for = lambda target_day: all(target_day in item.exact_single_days for item in iface_results)

    report_day = cycle.reference_date
    prev_day = report_day - timedelta(days=1)

    for candidate in (report_day, prev_day):
        if iface_results and all_have_exact_for(candidate):
            merged_exact_single[candidate] = sum(
                (item.exact_single_days[candidate] for item in iface_results), TrafficBytes()
            )

    report_day_tb = merged_exact_single.get(report_day, merged_daily.get(report_day, TrafficBytes()))
    report_day_rx = bytes_to_unit(report_day_tb.rx, divisor)
    report_day_tx = bytes_to_unit(report_day_tb.tx, divisor)
    report_day_billable = bytes_to_unit(billable_bytes(report_day_tb, mode), divisor)

    prev_day_billable: float | None = None
    day_over_day_pct: float | None = None
    if prev_day >= cycle.start_date:
        prev_day_tb = merged_exact_single.get(prev_day, merged_daily.get(prev_day, TrafficBytes()))
        prev_day_billable = bytes_to_unit(billable_bytes(prev_day_tb, mode), divisor)
        if prev_day_billable > 0:
            day_over_day_pct = ((report_day_billable - prev_day_billable) / prev_day_billable) * 100.0

    # Daily average & projection
    daily_avg = cycle_billable / cycle.elapsed_days
    projected_total = daily_avg * cycle.total_days

    # Quota analytics
    usage_pct: float | None = None
    remaining_quota: float | None = None
    daily_budget_remaining: float | None = None
    projected_pct: float | None = None

    if config.monthly_limit > 0:
        usage_pct = (cycle_billable / config.monthly_limit) * 100.0
        remaining_quota = max(0.0, config.monthly_limit - cycle_billable)
        if cycle.remaining_days > 0:
            daily_budget_remaining = remaining_quota / cycle.remaining_days
        else:
            daily_budget_remaining = remaining_quota
        projected_pct = (projected_total / config.monthly_limit) * 100.0

    # Alerts
    alerts: list[AlertItem] = []
    if usage_pct is not None and config.alert_thresholds:
        breached = [t for t in config.alert_thresholds if usage_pct >= t]
        if breached:
            highest = max(breached)
            level = "critical" if (usage_pct >= 95.0 or highest >= 100.0) else "warning"
            alerts.append(
                AlertItem(
                    level=level,
                    code="quota_threshold",
                    message_zh=f"周期流量已达配额 {usage_pct:.1f}%（超过 {highest:g}% 告警阈值）",
                    message_en=f"Cycle usage reached {usage_pct:.1f}% of quota (exceeded {highest:g}% threshold)",
                )
            )

    if (
        config.daily_surge_multiplier > 0
        and cycle.elapsed_days >= 3
        and daily_avg > 0
        and report_day_billable >= config.daily_surge_min
        and report_day_billable >= daily_avg * config.daily_surge_multiplier
    ):
        ratio = report_day_billable / daily_avg
        alerts.append(
            AlertItem(
                level="warning",
                code="daily_surge",
                message_zh=(
                    f"{report_day} 单日流量 {report_day_billable:.2f} {config.traffic_unit} "
                    f"异常偏高，为周期日均的 {ratio:.1f} 倍"
                ),
                message_en=(
                    f"Traffic spike on {report_day}: {report_day_billable:.2f} {config.traffic_unit} "
                    f"({ratio:.1f}x cycle daily average)"
                ),
            )
        )

    if any(a.level == "critical" for a in alerts):
        status_level = "critical"
    elif any(a.level == "warning" for a in alerts):
        status_level = "warning"
    else:
        status_level = "ok"

    # Recent days breakdown (newest first, capped to cycle start and TREND_DAYS)
    recent_days_list: list[DailySummary] = []
    if config.trend_days > 0:
        for offset in range(config.trend_days):
            d = report_day - timedelta(days=offset)
            if d < cycle.start_date:
                break
            tb = merged_exact_single.get(d, merged_daily.get(d, TrafficBytes()))
            recent_days_list.append(
                DailySummary(
                    day=d,
                    rx=bytes_to_unit(tb.rx, divisor),
                    tx=bytes_to_unit(tb.tx, divisor),
                    billable=bytes_to_unit(billable_bytes(tb, mode), divisor),
                )
            )

    precision = _combine_precision([item.timezone_precision for item in iface_results])

    return TrafficReport(
        server_name=config.server_name,
        interfaces=config.interfaces,
        cycle=cycle,
        reset_timezone_name=config.reset_timezone_name,
        generated_at=generated_at,
        report_mode=report_mode,
        billing_mode=mode,
        traffic_unit=config.traffic_unit,
        unit_divisor=divisor,
        cycle_rx=cycle_rx,
        cycle_tx=cycle_tx,
        cycle_total=cycle_total,
        cycle_billable=cycle_billable,
        report_day_rx=report_day_rx,
        report_day_tx=report_day_tx,
        report_day_billable=report_day_billable,
        prev_day_billable=prev_day_billable,
        day_over_day_pct=day_over_day_pct,
        daily_avg=daily_avg,
        monthly_limit=config.monthly_limit,
        usage_pct=usage_pct,
        remaining_quota=remaining_quota,
        daily_budget_remaining=daily_budget_remaining,
        projected_total=projected_total,
        projected_pct=projected_pct,
        alerts=tuple(alerts),
        status_level=status_level,
        recent_days=tuple(recent_days_list),
        interface_summaries=interface_summaries,
        timezone_precision=precision,
        prev_cycle_summary=prev_cycle_summary,
    )
