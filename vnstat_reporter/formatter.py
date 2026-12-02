"""Report formatters for Plain Text, HTML Email, and Telegram HTML."""

from __future__ import annotations

import html
from typing import Mapping

from .analytics import TrafficReport

BILLING_MODE_LABELS: Mapping[str, Mapping[str, str]] = {
    "zh": {
        "both": "双向累计 (RX + TX)",
        "max": "单向取大 max(RX, TX)",
        "tx": "仅出站 (TX)",
        "rx": "仅入站 (RX)",
    },
    "en": {
        "both": "Bidirectional (RX + TX)",
        "max": "One-way Max (max(RX, TX))",
        "tx": "Outbound Only (TX)",
        "rx": "Inbound Only (RX)",
    },
}

STRINGS: Mapping[str, Mapping[str, str]] = {
    "zh": {
        "report_daily": "流量日报",
        "report_closing": "流量周期结单",
        "tag_warning": "[警告]",
        "tag_critical": "[超额告警]",
        "server": "服务器",
        "interfaces": "监控网卡",
        "cycle": "计费周期",
        "cutoff": "统计截止",
        "timezone": "重置时区",
        "billing_mode": "计费规则",
        "progress": "周期进度",
        "days_fmt": "第 {elapsed}/{total} 天（剩余 {rem} 天）",
        "section_cycle": "周期累计",
        "section_day": "单日统计 ({day})",
        "section_quota": "配额与预测",
        "section_alerts": "告警提示",
        "section_interfaces": "分网卡明细",
        "section_recent": "近期每日明细",
        "section_prev_cycle": "上一周期最终结单",
        "rx": "下载 (RX)",
        "tx": "上传 (TX)",
        "total": "总计 (RX+TX)",
        "billable": "计费流量",
        "daily_avg": "周期日均",
        "dod": "较前日环比",
        "quota_usage": "配额已用",
        "quota_remaining": "剩余配额",
        "daily_budget": "剩余日均预算",
        "projected": "预计周期总计",
        "col_date": "日期",
        "col_iface": "网卡",
        "tz_approx_note": "注：重置时区与系统时区不同且 vnStat 小时数据未覆盖完整周期，周期累计按日记录估算；建议在 /etc/vnstat.conf 中设置 HourlyHours 800 以获得全周期小时级精度。",
        "generated_at": "生成时间",
    },
    "en": {
        "report_daily": "Daily Traffic Report",
        "report_closing": "Billing Cycle Closing Report",
        "tag_warning": "[WARNING]",
        "tag_critical": "[CRITICAL]",
        "server": "Server",
        "interfaces": "Interface(s)",
        "cycle": "Billing Cycle",
        "cutoff": "Cutoff Date",
        "timezone": "Reset Timezone",
        "billing_mode": "Billing Mode",
        "progress": "Cycle Progress",
        "days_fmt": "Day {elapsed}/{total} ({rem}d remaining)",
        "section_cycle": "Cycle Summary",
        "section_day": "Daily Breakdown ({day})",
        "section_quota": "Quota & Forecast",
        "section_alerts": "Alerts",
        "section_interfaces": "Per-Interface Breakdown",
        "section_recent": "Recent Daily Usage",
        "section_prev_cycle": "Previous Cycle Final Summary",
        "rx": "Download (RX)",
        "tx": "Upload (TX)",
        "total": "Total (RX+TX)",
        "billable": "Billable",
        "daily_avg": "Daily Average",
        "dod": "Day-over-Day",
        "quota_usage": "Quota Used",
        "quota_remaining": "Remaining",
        "daily_budget": "Daily Budget Left",
        "projected": "Projected Total",
        "col_date": "Date",
        "col_iface": "Interface",
        "tz_approx_note": "Note: Reset timezone differs from server local timezone and vnStat hourly history does not span the full cycle; cycle total uses daily buckets. Set 'HourlyHours 800' in /etc/vnstat.conf for full-cycle hourly accuracy.",
        "generated_at": "Generated",
    },
}


def _s(lang: str, key: str) -> str:
    return STRINGS.get(lang, STRINGS["zh"])[key]


def _billing_label(lang: str, mode: str) -> str:
    return BILLING_MODE_LABELS.get(lang, BILLING_MODE_LABELS["zh"]).get(mode, mode)


def render_progress_bar(percent: float, width: int = 12) -> str:
    clamped = max(0.0, min(percent, 100.0))
    filled = int(round((clamped / 100.0) * width))
    return f"[{'█' * filled}{'░' * (width - filled)}] {percent:.1f}%"


def _fmt_dod(pct: float | None) -> str:
    if pct is None:
        return "N/A"
    sign = "+" if pct >= 0 else ""
    return f"{sign}{pct:.1f}%"


def _is_closing(report: TrafficReport) -> bool:
    return report.report_mode == "prev_cycle" or report.cycle.is_closing_day


def format_subject(report: TrafficReport, lang: str = "zh") -> str:
    """Format a concise email/report subject line."""
    unit = report.traffic_unit
    title = _s(lang, "report_closing") if _is_closing(report) else _s(lang, "report_daily")
    prefix = ""
    if report.status_level == "critical":
        prefix = f"{_s(lang, 'tag_critical')} "
    elif report.status_level == "warning":
        prefix = f"{_s(lang, 'tag_warning')} "

    if report.usage_pct is not None:
        usage_part = f"{report.usage_pct:.1f}% ({report.cycle_billable:.2f}/{report.monthly_limit:g} {unit})"
    else:
        usage_part = f"{report.cycle_billable:.2f} {unit}"

    if lang == "zh":
        return f"{prefix}【{title}】{report.server_name} {usage_part} | {report.cycle.reference_date}"
    return f"{prefix}[{title}] {report.server_name}: {usage_part} | {report.cycle.reference_date}"


def format_plain_text(report: TrafficReport, lang: str = "zh") -> str:
    """Render a clean plain-text report suitable for terminals and plain email."""
    u = report.traffic_unit
    title = _s(lang, "report_closing") if _is_closing(report) else _s(lang, "report_daily")
    sep = "-" * 48

    lines: list[str] = [
        f"{title} - {report.server_name}",
        "=" * 48,
        f"{_s(lang, 'server')}: {report.server_name}",
        f"{_s(lang, 'interfaces')}: {', '.join(report.interfaces)}",
        f"{_s(lang, 'cycle')}: {report.cycle.start_date} ~ {report.cycle.end_date}",
        f"{_s(lang, 'cutoff')}: {report.cycle.reference_date}",
        f"{_s(lang, 'timezone')}: {report.reset_timezone_name}",
        f"{_s(lang, 'billing_mode')}: {_billing_label(lang, report.billing_mode)}",
        f"{_s(lang, 'progress')}: {_s(lang, 'days_fmt').format(elapsed=report.cycle.elapsed_days, total=report.cycle.total_days, rem=report.cycle.remaining_days)}",
    ]

    if report.alerts:
        lines.extend(["", f"[!] {_s(lang, 'section_alerts')}", sep])
        for alert in report.alerts:
            msg = alert.message_zh if lang == "zh" else alert.message_en
            lines.append(f"  * [{alert.level.upper()}] {msg}")

    lines.extend(
        [
            "",
            _s(lang, "section_cycle"),
            sep,
            f"  {_s(lang, 'rx')}: {report.cycle_rx:.2f} {u}",
            f"  {_s(lang, 'tx')}: {report.cycle_tx:.2f} {u}",
            f"  {_s(lang, 'total')}: {report.cycle_total:.2f} {u}",
            f"  {_s(lang, 'billable')}: {report.cycle_billable:.2f} {u}",
            f"  {_s(lang, 'daily_avg')}: {report.daily_avg:.2f} {u}/d",
        ]
    )

    if report.usage_pct is not None and report.remaining_quota is not None:
        proj_str = f"{report.projected_total:.2f} {u}"
        if report.projected_pct is not None:
            proj_str += f" ({report.projected_pct:.1f}%)"
        lines.extend(
            [
                "",
                _s(lang, "section_quota"),
                sep,
                f"  {_s(lang, 'quota_usage')}: {render_progress_bar(report.usage_pct)} ({report.cycle_billable:.2f}/{report.monthly_limit:g} {u})",
                f"  {_s(lang, 'quota_remaining')}: {report.remaining_quota:.2f} {u}",
                f"  {_s(lang, 'daily_budget')}: {report.daily_budget_remaining:.2f} {u}/d",
                f"  {_s(lang, 'projected')}: {proj_str}",
            ]
        )

    lines.extend(
        [
            "",
            _s(lang, "section_day").format(day=report.cycle.reference_date),
            sep,
            f"  {_s(lang, 'rx')}: {report.report_day_rx:.2f} {u}",
            f"  {_s(lang, 'tx')}: {report.report_day_tx:.2f} {u}",
            f"  {_s(lang, 'billable')}: {report.report_day_billable:.2f} {u}",
            f"  {_s(lang, 'dod')}: {_fmt_dod(report.day_over_day_pct)}",
        ]
    )

    if len(report.interface_summaries) > 1:
        lines.extend(["", _s(lang, "section_interfaces"), sep])
        lines.append(f"  {'Interface':<12} {'RX':>10} {'TX':>10} {'Billable':>10}")
        for item in report.interface_summaries:
            lines.append(
                f"  {item.interface:<12} {item.rx:>8.2f} {u} {item.tx:>8.2f} {u} {item.billable:>8.2f} {u}"
            )

    if report.recent_days:
        lines.extend(["", _s(lang, "section_recent"), sep])
        lines.append(f"  {_s(lang, 'col_date'):<12} {'RX':>11} {'TX':>11} {'Billable':>11}")
        for item in report.recent_days:
            lines.append(
                f"  {item.day.isoformat():<12} {item.rx:>7.2f} {u} {item.tx:>7.2f} {u} {item.billable:>7.2f} {u}"
            )

    if report.prev_cycle_summary is not None:
        prev = report.prev_cycle_summary
        pct_part = f" ({prev.usage_pct:.1f}%)" if prev.usage_pct is not None else ""
        lines.extend(
            [
                "",
                _s(lang, "section_prev_cycle"),
                sep,
                f"  {_s(lang, 'cycle')}: {prev.cycle.start_date} ~ {prev.cycle.end_date}",
                f"  {_s(lang, 'rx')}: {prev.rx:.2f} {u} | {_s(lang, 'tx')}: {prev.tx:.2f} {u}",
                f"  {_s(lang, 'billable')}: {prev.billable:.2f} {u}{pct_part}",
            ]
        )

    if report.timezone_precision == "daily_approx":
        lines.extend(["", _s(lang, "tz_approx_note")])

    lines.extend(
        [
            "",
            sep,
            f"{_s(lang, 'generated_at')}: {report.generated_at.strftime('%Y-%m-%d %H:%M:%S %Z')}",
        ]
    )
    return "\n".join(lines)


def format_html_email(report: TrafficReport, lang: str = "zh") -> str:
    """Render a clean responsive HTML email report with inline styles."""
    u = html.escape(report.traffic_unit)
    esc = html.escape
    title = _s(lang, "report_closing") if _is_closing(report) else _s(lang, "report_daily")

    accent_map = {
        "ok": ("#0f766e", "#ecfdf5", "#065f46"),
        "warning": ("#b45309", "#fffbeb", "#92400e"),
        "critical": ("#b91c1c", "#fef2f2", "#991b1b"),
    }
    accent, badge_bg, badge_fg = accent_map.get(report.status_level, accent_map["ok"])

    alerts_html = ""
    if report.alerts:
        items_html = "".join(
            f"<li style='margin:4px 0;'>{esc(a.message_zh if lang == 'zh' else a.message_en)}</li>"
            for a in report.alerts
        )
        alerts_html = (
            f"<div style='background:{badge_bg};border-left:4px solid {accent};color:{badge_fg};"
            f"padding:12px 16px;border-radius:6px;margin:16px 0;'>"
            f"<strong>{esc(_s(lang, 'section_alerts'))}</strong>"
            f"<ul style='margin:6px 0 0 18px;padding:0;'>{items_html}</ul></div>"
        )

    quota_html = ""
    if report.usage_pct is not None and report.remaining_quota is not None:
        bar_pct = min(max(report.usage_pct, 0.0), 100.0)
        proj_str = f"{report.projected_total:.2f} {u}"
        if report.projected_pct is not None:
            proj_str += f" ({report.projected_pct:.1f}%)"
        quota_html = f"""
        <div style="margin:18px 0;padding:14px 16px;background:#f8fafc;border:1px solid #e2e8f0;border-radius:8px;">
          <div style="font-weight:600;color:#1e293b;margin-bottom:8px;">{esc(_s(lang, 'section_quota'))}</div>
          <div style="background:#e2e8f0;border-radius:999px;height:12px;overflow:hidden;margin-bottom:8px;">
            <div style="background:{accent};width:{bar_pct:.1f}%;height:100%;"></div>
          </div>
          <table style="width:100%;border-collapse:collapse;font-size:13px;color:#334155;">
            <tr>
              <td style="padding:4px 0;">{esc(_s(lang, 'quota_usage'))}</td>
              <td style="padding:4px 0;text-align:right;font-weight:600;">{report.usage_pct:.1f}% ({report.cycle_billable:.2f} / {report.monthly_limit:g} {u})</td>
            </tr>
            <tr>
              <td style="padding:4px 0;">{esc(_s(lang, 'quota_remaining'))}</td>
              <td style="padding:4px 0;text-align:right;">{report.remaining_quota:.2f} {u}</td>
            </tr>
            <tr>
              <td style="padding:4px 0;">{esc(_s(lang, 'daily_budget'))}</td>
              <td style="padding:4px 0;text-align:right;">{report.daily_budget_remaining:.2f} {u}/d</td>
            </tr>
            <tr>
              <td style="padding:4px 0;">{esc(_s(lang, 'projected'))}</td>
              <td style="padding:4px 0;text-align:right;">{proj_str}</td>
            </tr>
          </table>
        </div>
        """

    iface_html = ""
    if len(report.interface_summaries) > 1:
        rows = "".join(
            f"<tr>"
            f"<td style='padding:6px 8px;border-bottom:1px solid #e2e8f0;'>{esc(i.interface)}</td>"
            f"<td style='padding:6px 8px;border-bottom:1px solid #e2e8f0;text-align:right;'>{i.rx:.2f} {u}</td>"
            f"<td style='padding:6px 8px;border-bottom:1px solid #e2e8f0;text-align:right;'>{i.tx:.2f} {u}</td>"
            f"<td style='padding:6px 8px;border-bottom:1px solid #e2e8f0;text-align:right;font-weight:600;'>{i.billable:.2f} {u}</td>"
            f"</tr>"
            for i in report.interface_summaries
        )
        iface_html = f"""
        <h3 style="font-size:14px;color:#1e293b;margin:20px 0 8px;">{esc(_s(lang, 'section_interfaces'))}</h3>
        <table style="width:100%;border-collapse:collapse;font-size:13px;color:#334155;">
          <thead>
            <tr style="background:#f1f5f9;">
              <th style="padding:6px 8px;text-align:left;">{esc(_s(lang, 'col_iface'))}</th>
              <th style="padding:6px 8px;text-align:right;">RX</th>
              <th style="padding:6px 8px;text-align:right;">TX</th>
              <th style="padding:6px 8px;text-align:right;">{esc(_s(lang, 'billable'))}</th>
            </tr>
          </thead>
          <tbody>{rows}</tbody>
        </table>
        """

    recent_html = ""
    if report.recent_days:
        rows = "".join(
            f"<tr>"
            f"<td style='padding:6px 8px;border-bottom:1px solid #e2e8f0;'>{d.day.isoformat()}</td>"
            f"<td style='padding:6px 8px;border-bottom:1px solid #e2e8f0;text-align:right;'>{d.rx:.2f} {u}</td>"
            f"<td style='padding:6px 8px;border-bottom:1px solid #e2e8f0;text-align:right;'>{d.tx:.2f} {u}</td>"
            f"<td style='padding:6px 8px;border-bottom:1px solid #e2e8f0;text-align:right;font-weight:600;'>{d.billable:.2f} {u}</td>"
            f"</tr>"
            for d in report.recent_days
        )
        recent_html = f"""
        <h3 style="font-size:14px;color:#1e293b;margin:20px 0 8px;">{esc(_s(lang, 'section_recent'))}</h3>
        <table style="width:100%;border-collapse:collapse;font-size:13px;color:#334155;">
          <thead>
            <tr style="background:#f1f5f9;">
              <th style="padding:6px 8px;text-align:left;">{esc(_s(lang, 'col_date'))}</th>
              <th style="padding:6px 8px;text-align:right;">RX</th>
              <th style="padding:6px 8px;text-align:right;">TX</th>
              <th style="padding:6px 8px;text-align:right;">{esc(_s(lang, 'billable'))}</th>
            </tr>
          </thead>
          <tbody>{rows}</tbody>
        </table>
        """

    prev_html = ""
    if report.prev_cycle_summary is not None:
        prev = report.prev_cycle_summary
        pct_part = f" ({prev.usage_pct:.1f}%)" if prev.usage_pct is not None else ""
        prev_html = f"""
        <div style="margin:18px 0;padding:12px 16px;background:#f8fafc;border:1px solid #cbd5e1;border-radius:8px;font-size:13px;color:#334155;">
          <div style="font-weight:600;color:#0f172a;margin-bottom:6px;">{esc(_s(lang, 'section_prev_cycle'))}</div>
          <div>{esc(_s(lang, 'cycle'))}: {prev.cycle.start_date} ~ {prev.cycle.end_date}</div>
          <div>RX: {prev.rx:.2f} {u} &nbsp;|&nbsp; TX: {prev.tx:.2f} {u} &nbsp;|&nbsp; <strong>{esc(_s(lang, 'billable'))}: {prev.billable:.2f} {u}{pct_part}</strong></div>
        </div>
        """

    tz_note_html = ""
    if report.timezone_precision == "daily_approx":
        tz_note_html = (
            f"<p style='font-size:12px;color:#64748b;margin-top:14px;'>"
            f"{esc(_s(lang, 'tz_approx_note'))}</p>"
        )

    days_text = _s(lang, "days_fmt").format(
        elapsed=report.cycle.elapsed_days,
        total=report.cycle.total_days,
        rem=report.cycle.remaining_days,
    )

    return f"""<!DOCTYPE html>
<html lang="{esc(lang)}">
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1.0"></head>
<body style="margin:0;padding:16px;background:#f1f5f9;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;">
  <div style="max-width:620px;margin:0 auto;background:#ffffff;border-radius:10px;overflow:hidden;box-shadow:0 2px 10px rgba(15,23,42,0.08);">
    <div style="background:{accent};color:#ffffff;padding:18px 22px;">
      <div style="font-size:18px;font-weight:700;">{esc(title)} &middot; {esc(report.server_name)}</div>
      <div style="font-size:13px;opacity:0.9;margin-top:4px;">{report.cycle.start_date} ~ {report.cycle.end_date} ({esc(report.reset_timezone_name)})</div>
    </div>
    <div style="padding:20px 22px;">
      <table style="width:100%;border-collapse:collapse;font-size:13px;color:#475569;margin-bottom:12px;">
        <tr><td style="padding:3px 0;">{esc(_s(lang, 'interfaces'))}</td><td style="text-align:right;font-weight:500;color:#0f172a;">{esc(', '.join(report.interfaces))}</td></tr>
        <tr><td style="padding:3px 0;">{esc(_s(lang, 'cutoff'))}</td><td style="text-align:right;font-weight:500;color:#0f172a;">{report.cycle.reference_date}</td></tr>
        <tr><td style="padding:3px 0;">{esc(_s(lang, 'billing_mode'))}</td><td style="text-align:right;font-weight:500;color:#0f172a;">{esc(_billing_label(lang, report.billing_mode))}</td></tr>
        <tr><td style="padding:3px 0;">{esc(_s(lang, 'progress'))}</td><td style="text-align:right;font-weight:500;color:#0f172a;">{esc(days_text)}</td></tr>
      </table>

      {alerts_html}
      {quota_html}

      <table style="width:100%;border-collapse:separate;border-spacing:8px 0;margin:14px -8px;">
        <tr>
          <td style="width:50%;vertical-align:top;background:#f8fafc;border:1px solid #e2e8f0;border-radius:8px;padding:12px;">
            <div style="font-size:12px;color:#64748b;margin-bottom:6px;font-weight:600;">{esc(_s(lang, 'section_cycle'))}</div>
            <div style="font-size:20px;font-weight:700;color:#0f172a;margin-bottom:6px;">{report.cycle_billable:.2f} {u}</div>
            <div style="font-size:12px;color:#475569;">RX: {report.cycle_rx:.2f} {u}<br>TX: {report.cycle_tx:.2f} {u}<br>{esc(_s(lang, 'daily_avg'))}: {report.daily_avg:.2f} {u}/d</div>
          </td>
          <td style="width:50%;vertical-align:top;background:#f8fafc;border:1px solid #e2e8f0;border-radius:8px;padding:12px;">
            <div style="font-size:12px;color:#64748b;margin-bottom:6px;font-weight:600;">{esc(_s(lang, 'section_day').format(day=report.cycle.reference_date))}</div>
            <div style="font-size:20px;font-weight:700;color:#0f172a;margin-bottom:6px;">{report.report_day_billable:.2f} {u}</div>
            <div style="font-size:12px;color:#475569;">RX: {report.report_day_rx:.2f} {u}<br>TX: {report.report_day_tx:.2f} {u}<br>{esc(_s(lang, 'dod'))}: {esc(_fmt_dod(report.day_over_day_pct))}</div>
          </td>
        </tr>
      </table>

      {iface_html}
      {recent_html}
      {prev_html}
      {tz_note_html}

      <div style="margin-top:20px;padding-top:12px;border-top:1px solid #e2e8f0;font-size:11px;color:#94a3b8;">
        {esc(_s(lang, 'generated_at'))}: {esc(report.generated_at.strftime('%Y-%m-%d %H:%M:%S %Z'))}
      </div>
    </div>
  </div>
</body>
</html>"""


def format_telegram_html(report: TrafficReport, lang: str = "zh") -> str:
    """Render a compact, mobile-friendly Telegram HTML message."""
    esc = html.escape
    u = esc(report.traffic_unit)
    title = _s(lang, "report_closing") if _is_closing(report) else _s(lang, "report_daily")

    icon_map = {"ok": "📊", "warning": "⚠️", "critical": "🚨"}
    icon = icon_map.get(report.status_level, "📊")

    days_text = _s(lang, "days_fmt").format(
        elapsed=report.cycle.elapsed_days,
        total=report.cycle.total_days,
        rem=report.cycle.remaining_days,
    )

    lines: list[str] = [
        f"{icon} <b>{esc(title)} | {esc(report.server_name)}</b>",
        f"🌐 <code>{esc(', '.join(report.interfaces))}</code>  ·  🕒 <code>{esc(report.reset_timezone_name)}</code>",
        f"📅 {report.cycle.start_date} ~ {report.cycle.end_date} ({esc(days_text)})",
    ]

    if report.alerts:
        lines.append("")
        lines.append(f"<b>🔔 {esc(_s(lang, 'section_alerts'))}</b>")
        for alert in report.alerts:
            msg = alert.message_zh if lang == "zh" else alert.message_en
            lines.append(f"• {esc(msg)}")

    if report.usage_pct is not None and report.remaining_quota is not None:
        bar = render_progress_bar(report.usage_pct, width=10)
        proj_part = f"{report.projected_total:.2f} {u}"
        if report.projected_pct is not None:
            proj_part += f" ({report.projected_pct:.1f}%)"
        lines.extend(
            [
                "",
                f"<b>📈 {esc(_s(lang, 'section_quota'))}</b>",
                f"<code>{esc(bar)}</code>",
                f"• {esc(_s(lang, 'quota_usage'))}: <b>{report.cycle_billable:.2f} / {report.monthly_limit:g} {u}</b>",
                f"• {esc(_s(lang, 'quota_remaining'))}: {report.remaining_quota:.2f} {u} ({esc(_s(lang, 'daily_budget'))}: {report.daily_budget_remaining:.2f} {u}/d)",
                f"• {esc(_s(lang, 'projected'))}: {proj_part}",
            ]
        )

    lines.extend(
        [
            "",
            f"<b>📦 {esc(_s(lang, 'section_cycle'))}</b> ({esc(_billing_label(lang, report.billing_mode))})",
            f"• {esc(_s(lang, 'billable'))}: <b>{report.cycle_billable:.2f} {u}</b>  ({esc(_s(lang, 'daily_avg'))}: {report.daily_avg:.2f} {u}/d)",
            f"• RX: {report.cycle_rx:.2f} {u}  |  TX: {report.cycle_tx:.2f} {u}",
            "",
            f"<b>📆 {esc(_s(lang, 'section_day').format(day=report.cycle.reference_date))}</b>",
            f"• {esc(_s(lang, 'billable'))}: <b>{report.report_day_billable:.2f} {u}</b> ({esc(_s(lang, 'dod'))}: {esc(_fmt_dod(report.day_over_day_pct))})",
            f"• RX: {report.report_day_rx:.2f} {u}  |  TX: {report.report_day_tx:.2f} {u}",
        ]
    )

    if len(report.interface_summaries) > 1:
        iface_rows = [
            f"{i.interface:<8} {i.rx:>6.2f} / {i.tx:>6.2f} ({i.billable:>6.2f})"
            for i in report.interface_summaries
        ]
        lines.extend(
            [
                "",
                f"<b>🔌 {esc(_s(lang, 'section_interfaces'))} ({u})</b>",
                f"<pre>{esc(chr(10).join(iface_rows))}</pre>",
            ]
        )

    if report.recent_days:
        day_rows = [
            f"{d.day.strftime('%m-%d')}  ↓{d.rx:>6.2f}  ↑{d.tx:>6.2f}  ={d.billable:>6.2f}"
            for d in report.recent_days
        ]
        lines.extend(
            [
                "",
                f"<b>🗓 {esc(_s(lang, 'section_recent'))} ({u})</b>",
                f"<pre>{esc(chr(10).join(day_rows))}</pre>",
            ]
        )

    if report.prev_cycle_summary is not None:
        prev = report.prev_cycle_summary
        pct_part = f" ({prev.usage_pct:.1f}%)" if prev.usage_pct is not None else ""
        lines.extend(
            [
                "",
                f"<b>🧾 {esc(_s(lang, 'section_prev_cycle'))}</b> ({prev.cycle.start_date} ~ {prev.cycle.end_date})",
                f"• {esc(_s(lang, 'billable'))}: <b>{prev.billable:.2f} {u}{pct_part}</b> (RX {prev.rx:.2f} / TX {prev.tx:.2f})",
            ]
        )

    if report.timezone_precision == "daily_approx":
        lines.append(f"\n<i>{esc(_s(lang, 'tz_approx_note'))}</i>")

    return "\n".join(lines)
