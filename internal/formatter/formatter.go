// Package formatter renders traffic reports as Plain Text, HTML Email, and Telegram HTML.
package formatter

import (
	"fmt"
	"html"
	"math"
	"strings"

	"github.com/wade6716/vnstat-reporter/internal/analytics"
	"github.com/wade6716/vnstat-reporter/internal/billing"
)

var billingModeLabels = map[string]map[string]string{
	"zh": {
		"both": "双向累计 (RX + TX)",
		"max":  "单向取大 max(RX, TX)",
		"tx":   "仅出站 (TX)",
		"rx":   "仅入站 (RX)",
	},
	"en": {
		"both": "Bidirectional (RX + TX)",
		"max":  "One-way Max (max(RX, TX))",
		"tx":   "Outbound Only (TX)",
		"rx":   "Inbound Only (RX)",
	},
}

var i18nStrings = map[string]map[string]string{
	"zh": {
		"report_daily":       "流量日报",
		"report_closing":     "流量周期结单",
		"tag_warning":        "[警告]",
		"tag_critical":       "[超额告警]",
		"server":             "服务器",
		"interfaces":         "监控网卡",
		"cycle":              "计费周期",
		"cutoff":             "统计截止",
		"timezone":           "重置时区",
		"report_timezone":    "统计时区",
		"billing_mode":       "计费规则",
		"progress":           "周期进度",
		"days_fmt":           "第 %d/%d 天（剩余 %d 天）",
		"section_cycle":      "周期累计",
		"section_day":        "单日统计 (%s)",
		"section_quota":      "配额与预测",
		"section_alerts":     "告警提示",
		"section_interfaces": "分网卡明细",
		"section_recent":     "近期每日明细",
		"section_prev_cycle": "上一周期最终结单",
		"rx":                 "下载 (RX)",
		"tx":                 "上传 (TX)",
		"total":              "总计 (RX+TX)",
		"billable":           "计费流量",
		"daily_avg":          "周期日均",
		"dod":                "较前日环比",
		"quota_usage":        "配额已用",
		"quota_remaining":    "剩余配额",
		"daily_budget":       "剩余日均预算",
		"projected":          "预计周期总计",
		"col_date":           "日期",
		"col_iface":          "网卡",
		"tz_approx_note":     "注：重置时区与系统时区不同且 vnStat 小时数据未覆盖完整周期，周期累计按日记录估算；建议在 /etc/vnstat.conf 中设置 HourlyDays 35 以获得全周期小时级精度。",
		"generated_at":       "生成时间",
		"updated_at":         "更新时间",
	},
	"en": {
		"report_daily":       "Daily Traffic Report",
		"report_closing":     "Billing Cycle Closing Report",
		"tag_warning":        "[WARNING]",
		"tag_critical":       "[CRITICAL]",
		"server":             "Server",
		"interfaces":         "Interface(s)",
		"cycle":              "Billing Cycle",
		"cutoff":             "Cutoff Date",
		"timezone":           "Reset Timezone",
		"report_timezone":    "Report Timezone",
		"billing_mode":       "Billing Mode",
		"progress":           "Cycle Progress",
		"days_fmt":           "Day %d/%d (%dd remaining)",
		"section_cycle":      "Cycle Summary",
		"section_day":        "Daily Breakdown (%s)",
		"section_quota":      "Quota & Forecast",
		"section_alerts":     "Alerts",
		"section_interfaces": "Per-Interface Breakdown",
		"section_recent":     "Recent Daily Usage",
		"section_prev_cycle": "Previous Cycle Final Summary",
		"rx":                 "Download (RX)",
		"tx":                 "Upload (TX)",
		"total":              "Total (RX+TX)",
		"billable":           "Billable",
		"daily_avg":          "Daily Average",
		"dod":                "Day-over-Day",
		"quota_usage":        "Quota Used",
		"quota_remaining":    "Remaining",
		"daily_budget":       "Daily Budget Left",
		"projected":          "Projected Total",
		"col_date":           "Date",
		"col_iface":          "Interface",
		"tz_approx_note":     "Note: Reset timezone differs from server local timezone and vnStat hourly history does not span the full cycle; cycle total uses daily buckets. Set 'HourlyDays 35' in /etc/vnstat.conf for full-cycle hourly accuracy.",
		"generated_at":       "Generated",
		"updated_at":         "Updated",
	},
}

func str(lang, key string) string {
	table, ok := i18nStrings[lang]
	if !ok {
		table = i18nStrings["zh"]
	}
	return table[key]
}

func billingLabel(lang, mode string) string {
	table, ok := billingModeLabels[lang]
	if !ok {
		table = billingModeLabels["zh"]
	}
	if label, ok := table[mode]; ok {
		return label
	}
	return mode
}

// RenderProgressBar renders a Unicode block progress bar with percentage label.
func RenderProgressBar(percent float64, width int) string {
	clamped := math.Max(0.0, math.Min(percent, 100.0))
	filled := int(math.Round((clamped / 100.0) * float64(width)))
	return fmt.Sprintf("[%s%s] %.1f%%", strings.Repeat("█", filled), strings.Repeat("░", width-filled), percent)
}

func fmtDoD(pct *float64) string {
	if pct == nil {
		return "N/A"
	}
	sign := ""
	if *pct >= 0 {
		sign = "+"
	}
	return fmt.Sprintf("%s%.1f%%", sign, *pct)
}

func isClosing(report analytics.TrafficReport) bool {
	return report.ReportMode == "prev_cycle" || report.Cycle.IsClosingDay()
}

func reportDisplayDay(report analytics.TrafficReport) billing.Date {
	if report.ReportDay != (billing.Date{}) {
		return report.ReportDay
	}
	return report.Cycle.ReferenceDate
}

func hasSeparateReportTZ(report analytics.TrafficReport) bool {
	return report.ReportTimezoneName != "" && report.ReportTimezoneName != report.ResetTimezoneName
}

// FormatSubject formats a concise email/report subject line.
func FormatSubject(report analytics.TrafficReport, lang string) string {
	unit := report.TrafficUnit
	title := str(lang, "report_daily")
	if isClosing(report) {
		title = str(lang, "report_closing")
	}

	prefix := ""
	switch report.StatusLevel {
	case "critical":
		prefix = str(lang, "tag_critical") + " "
	case "warning":
		prefix = str(lang, "tag_warning") + " "
	}

	var usagePart string
	if report.UsagePct != nil {
		usagePart = fmt.Sprintf("%.1f%% (%.2f/%g %s)", *report.UsagePct, report.CycleBillable, report.MonthlyLimit, unit)
	} else {
		usagePart = fmt.Sprintf("%.2f %s", report.CycleBillable, unit)
	}

	displayDay := reportDisplayDay(report)
	if lang == "zh" {
		return fmt.Sprintf("%s【%s】%s %s | %s", prefix, title, report.ServerName, usagePart, displayDay)
	}
	return fmt.Sprintf("%s[%s] %s: %s | %s", prefix, title, report.ServerName, usagePart, displayDay)
}

// FormatPlainText renders a clean plain-text report suitable for terminals and plain email.
func FormatPlainText(report analytics.TrafficReport, lang string) string {
	u := report.TrafficUnit
	title := str(lang, "report_daily")
	if isClosing(report) {
		title = str(lang, "report_closing")
	}
	sep := strings.Repeat("-", 48)
	daysText := fmt.Sprintf(str(lang, "days_fmt"), report.Cycle.ElapsedDays(), report.Cycle.TotalDays(), report.Cycle.RemainingDays())
	displayDay := reportDisplayDay(report)

	lines := []string{
		fmt.Sprintf("%s - %s", title, report.ServerName),
		strings.Repeat("=", 48),
		fmt.Sprintf("%s: %s", str(lang, "server"), report.ServerName),
		fmt.Sprintf("%s: %s", str(lang, "interfaces"), strings.Join(report.Interfaces, ", ")),
		fmt.Sprintf("%s: %s ~ %s", str(lang, "cycle"), report.Cycle.StartDate, report.Cycle.EndDate),
		fmt.Sprintf("%s: %s", str(lang, "cutoff"), displayDay),
		fmt.Sprintf("%s: %s", str(lang, "timezone"), report.ResetTimezoneName),
	}
	if hasSeparateReportTZ(report) {
		lines = append(lines, fmt.Sprintf("%s: %s", str(lang, "report_timezone"), report.ReportTimezoneName))
	}
	lines = append(lines,
		fmt.Sprintf("%s: %s", str(lang, "billing_mode"), billingLabel(lang, report.BillingMode)),
		fmt.Sprintf("%s: %s", str(lang, "progress"), daysText),
	)

	if len(report.Alerts) > 0 {
		lines = append(lines, "", fmt.Sprintf("[!] %s", str(lang, "section_alerts")), sep)
		for _, alert := range report.Alerts {
			msg := alert.MessageEn
			if lang == "zh" {
				msg = alert.MessageZh
			}
			lines = append(lines, fmt.Sprintf("  * [%s] %s", strings.ToUpper(alert.Level), msg))
		}
	}

	lines = append(lines,
		"",
		str(lang, "section_cycle"),
		sep,
		fmt.Sprintf("  %s: %.2f %s", str(lang, "rx"), report.CycleRx, u),
		fmt.Sprintf("  %s: %.2f %s", str(lang, "tx"), report.CycleTx, u),
		fmt.Sprintf("  %s: %.2f %s", str(lang, "total"), report.CycleTotal, u),
		fmt.Sprintf("  %s: %.2f %s", str(lang, "billable"), report.CycleBillable, u),
		fmt.Sprintf("  %s: %.2f %s/d", str(lang, "daily_avg"), report.DailyAvg, u),
	)

	if report.UsagePct != nil && report.RemainingQuota != nil && report.DailyBudgetRemaining != nil {
		projStr := fmt.Sprintf("%.2f %s", report.ProjectedTotal, u)
		if report.ProjectedPct != nil {
			projStr += fmt.Sprintf(" (%.1f%%)", *report.ProjectedPct)
		}
		lines = append(lines,
			"",
			str(lang, "section_quota"),
			sep,
			fmt.Sprintf("  %s: %s (%.2f/%g %s)", str(lang, "quota_usage"), RenderProgressBar(*report.UsagePct, 12), report.CycleBillable, report.MonthlyLimit, u),
			fmt.Sprintf("  %s: %.2f %s", str(lang, "quota_remaining"), *report.RemainingQuota, u),
			fmt.Sprintf("  %s: %.2f %s/d", str(lang, "daily_budget"), *report.DailyBudgetRemaining, u),
			fmt.Sprintf("  %s: %s", str(lang, "projected"), projStr),
		)
	}

	lines = append(lines,
		"",
		fmt.Sprintf(str(lang, "section_day"), displayDay),
		sep,
		fmt.Sprintf("  %s: %.2f %s", str(lang, "rx"), report.ReportDayRx, u),
		fmt.Sprintf("  %s: %.2f %s", str(lang, "tx"), report.ReportDayTx, u),
		fmt.Sprintf("  %s: %.2f %s", str(lang, "billable"), report.ReportDayBillable, u),
		fmt.Sprintf("  %s: %s", str(lang, "dod"), fmtDoD(report.DayOverDayPct)),
	)

	if len(report.InterfaceSummaries) > 1 {
		lines = append(lines, "", str(lang, "section_interfaces"), sep)
		lines = append(lines, fmt.Sprintf("  %-12s %10s %10s %10s", "Interface", "RX", "TX", "Billable"))
		for _, item := range report.InterfaceSummaries {
			lines = append(lines, fmt.Sprintf(
				"  %-12s %8.2f %s %8.2f %s %8.2f %s",
				item.Interface, item.Rx, u, item.Tx, u, item.Billable, u,
			))
		}
	}

	if len(report.RecentDays) > 0 {
		lines = append(lines, "", str(lang, "section_recent"), sep)
		lines = append(lines, fmt.Sprintf("  %-12s %11s %11s %11s", str(lang, "col_date"), "RX", "TX", "Billable"))
		for _, item := range report.RecentDays {
			lines = append(lines, fmt.Sprintf(
				"  %-12s %7.2f %s %7.2f %s %7.2f %s",
				item.Day.String(), item.Rx, u, item.Tx, u, item.Billable, u,
			))
		}
	}

	if report.PrevCycleSummary != nil {
		prev := report.PrevCycleSummary
		pctPart := ""
		if prev.UsagePct != nil {
			pctPart = fmt.Sprintf(" (%.1f%%)", *prev.UsagePct)
		}
		lines = append(lines,
			"",
			str(lang, "section_prev_cycle"),
			sep,
			fmt.Sprintf("  %s: %s ~ %s", str(lang, "cycle"), prev.Cycle.StartDate, prev.Cycle.EndDate),
			fmt.Sprintf("  %s: %.2f %s | %s: %.2f %s", str(lang, "rx"), prev.Rx, u, str(lang, "tx"), prev.Tx, u),
			fmt.Sprintf("  %s: %.2f %s%s", str(lang, "billable"), prev.Billable, u, pctPart),
		)
	}

	if report.TimezonePrecision == "daily_approx" {
		lines = append(lines, "", str(lang, "tz_approx_note"))
	}

	lines = append(lines,
		"",
		sep,
		fmt.Sprintf("%s: %s", str(lang, "generated_at"), report.GeneratedAt.Format("2006-01-02 15:04:05 MST")),
	)
	return strings.Join(lines, "\n")
}

// FormatHTMLEmail renders a clean responsive HTML email report with inline styles.
func FormatHTMLEmail(report analytics.TrafficReport, lang string) string {
	esc := html.EscapeString
	u := esc(report.TrafficUnit)
	title := str(lang, "report_daily")
	if isClosing(report) {
		title = str(lang, "report_closing")
	}

	accent, badgeBg, badgeFg := "#0f766e", "#ecfdf5", "#065f46"
	switch report.StatusLevel {
	case "warning":
		accent, badgeBg, badgeFg = "#b45309", "#fffbeb", "#92400e"
	case "critical":
		accent, badgeBg, badgeFg = "#b91c1c", "#fef2f2", "#991b1b"
	}

	alertsHTML := ""
	if len(report.Alerts) > 0 {
		var items strings.Builder
		for _, a := range report.Alerts {
			msg := a.MessageEn
			if lang == "zh" {
				msg = a.MessageZh
			}
			fmt.Fprintf(&items, "<li style='margin:4px 0;'>%s</li>", esc(msg))
		}
		alertsHTML = fmt.Sprintf(
			"<div style='background:%s;border-left:4px solid %s;color:%s;padding:12px 16px;border-radius:6px;margin:16px 0;'>"+
				"<strong>%s</strong>"+
				"<ul style='margin:6px 0 0 18px;padding:0;'>%s</ul></div>",
			badgeBg, accent, badgeFg, esc(str(lang, "section_alerts")), items.String(),
		)
	}

	quotaHTML := ""
	if report.UsagePct != nil && report.RemainingQuota != nil && report.DailyBudgetRemaining != nil {
		barPct := math.Min(math.Max(*report.UsagePct, 0.0), 100.0)
		projStr := fmt.Sprintf("%.2f %s", report.ProjectedTotal, u)
		if report.ProjectedPct != nil {
			projStr += fmt.Sprintf(" (%.1f%%)", *report.ProjectedPct)
		}
		quotaHTML = fmt.Sprintf(`
        <div style="margin:18px 0;padding:14px 16px;background:#f8fafc;border:1px solid #e2e8f0;border-radius:8px;">
          <div style="font-weight:600;color:#1e293b;margin-bottom:8px;">%s</div>
          <div style="background:#e2e8f0;border-radius:999px;height:12px;overflow:hidden;margin-bottom:8px;">
            <div style="background:%s;width:%.1f%%;height:100%%;"></div>
          </div>
          <table style="width:100%%;border-collapse:collapse;font-size:13px;color:#334155;">
            <tr>
              <td style="padding:4px 0;">%s</td>
              <td style="padding:4px 0;text-align:right;font-weight:600;">%.1f%% (%.2f / %g %s)</td>
            </tr>
            <tr>
              <td style="padding:4px 0;">%s</td>
              <td style="padding:4px 0;text-align:right;">%.2f %s</td>
            </tr>
            <tr>
              <td style="padding:4px 0;">%s</td>
              <td style="padding:4px 0;text-align:right;">%.2f %s/d</td>
            </tr>
            <tr>
              <td style="padding:4px 0;">%s</td>
              <td style="padding:4px 0;text-align:right;">%s</td>
            </tr>
          </table>
        </div>
        `,
			esc(str(lang, "section_quota")),
			accent, barPct,
			esc(str(lang, "quota_usage")), *report.UsagePct, report.CycleBillable, report.MonthlyLimit, u,
			esc(str(lang, "quota_remaining")), *report.RemainingQuota, u,
			esc(str(lang, "daily_budget")), *report.DailyBudgetRemaining, u,
			esc(str(lang, "projected")), projStr,
		)
	}

	ifaceHTML := ""
	if len(report.InterfaceSummaries) > 1 {
		var rows strings.Builder
		for _, i := range report.InterfaceSummaries {
			fmt.Fprintf(&rows,
				"<tr>"+
					"<td style='padding:6px 8px;border-bottom:1px solid #e2e8f0;'>%s</td>"+
					"<td style='padding:6px 8px;border-bottom:1px solid #e2e8f0;text-align:right;'>%.2f %s</td>"+
					"<td style='padding:6px 8px;border-bottom:1px solid #e2e8f0;text-align:right;'>%.2f %s</td>"+
					"<td style='padding:6px 8px;border-bottom:1px solid #e2e8f0;text-align:right;font-weight:600;'>%.2f %s</td>"+
					"</tr>",
				esc(i.Interface), i.Rx, u, i.Tx, u, i.Billable, u,
			)
		}
		ifaceHTML = fmt.Sprintf(`
        <h3 style="font-size:14px;color:#1e293b;margin:20px 0 8px;">%s</h3>
        <table style="width:100%%;border-collapse:collapse;font-size:13px;color:#334155;">
          <thead>
            <tr style="background:#f1f5f9;">
              <th style="padding:6px 8px;text-align:left;">%s</th>
              <th style="padding:6px 8px;text-align:right;">RX</th>
              <th style="padding:6px 8px;text-align:right;">TX</th>
              <th style="padding:6px 8px;text-align:right;">%s</th>
            </tr>
          </thead>
          <tbody>%s</tbody>
        </table>
        `, esc(str(lang, "section_interfaces")), esc(str(lang, "col_iface")), esc(str(lang, "billable")), rows.String())
	}

	recentHTML := ""
	if len(report.RecentDays) > 0 {
		var rows strings.Builder
		for _, d := range report.RecentDays {
			fmt.Fprintf(&rows,
				"<tr>"+
					"<td style='padding:6px 8px;border-bottom:1px solid #e2e8f0;'>%s</td>"+
					"<td style='padding:6px 8px;border-bottom:1px solid #e2e8f0;text-align:right;'>%.2f %s</td>"+
					"<td style='padding:6px 8px;border-bottom:1px solid #e2e8f0;text-align:right;'>%.2f %s</td>"+
					"<td style='padding:6px 8px;border-bottom:1px solid #e2e8f0;text-align:right;font-weight:600;'>%.2f %s</td>"+
					"</tr>",
				d.Day.String(), d.Rx, u, d.Tx, u, d.Billable, u,
			)
		}
		recentHTML = fmt.Sprintf(`
        <h3 style="font-size:14px;color:#1e293b;margin:20px 0 8px;">%s</h3>
        <table style="width:100%%;border-collapse:collapse;font-size:13px;color:#334155;">
          <thead>
            <tr style="background:#f1f5f9;">
              <th style="padding:6px 8px;text-align:left;">%s</th>
              <th style="padding:6px 8px;text-align:right;">RX</th>
              <th style="padding:6px 8px;text-align:right;">TX</th>
              <th style="padding:6px 8px;text-align:right;">%s</th>
            </tr>
          </thead>
          <tbody>%s</tbody>
        </table>
        `, esc(str(lang, "section_recent")), esc(str(lang, "col_date")), esc(str(lang, "billable")), rows.String())
	}

	prevHTML := ""
	if report.PrevCycleSummary != nil {
		prev := report.PrevCycleSummary
		pctPart := ""
		if prev.UsagePct != nil {
			pctPart = fmt.Sprintf(" (%.1f%%)", *prev.UsagePct)
		}
		prevHTML = fmt.Sprintf(`
        <div style="margin:18px 0;padding:12px 16px;background:#f8fafc;border:1px solid #cbd5e1;border-radius:8px;font-size:13px;color:#334155;">
          <div style="font-weight:600;color:#0f172a;margin-bottom:6px;">%s</div>
          <div>%s: %s ~ %s</div>
          <div>RX: %.2f %s &nbsp;|&nbsp; TX: %.2f %s &nbsp;|&nbsp; <strong>%s: %.2f %s%s</strong></div>
        </div>
        `,
			esc(str(lang, "section_prev_cycle")),
			esc(str(lang, "cycle")), prev.Cycle.StartDate, prev.Cycle.EndDate,
			prev.Rx, u, prev.Tx, u, esc(str(lang, "billable")), prev.Billable, u, pctPart,
		)
	}

	tzNoteHTML := ""
	if report.TimezonePrecision == "daily_approx" {
		tzNoteHTML = fmt.Sprintf("<p style='font-size:12px;color:#64748b;margin-top:14px;'>%s</p>", esc(str(lang, "tz_approx_note")))
	}

	displayDay := reportDisplayDay(report)
	daysText := fmt.Sprintf(str(lang, "days_fmt"), report.Cycle.ElapsedDays(), report.Cycle.TotalDays(), report.Cycle.RemainingDays())
	daySection := fmt.Sprintf(str(lang, "section_day"), displayDay)

	tzRowsHTML := ""
	if hasSeparateReportTZ(report) {
		tzRowsHTML = fmt.Sprintf(
			`<tr><td style="padding:3px 0;">%s</td><td style="text-align:right;font-weight:500;color:#0f172a;">%s</td></tr>`+
				`<tr><td style="padding:3px 0;">%s</td><td style="text-align:right;font-weight:500;color:#0f172a;">%s</td></tr>`,
			esc(str(lang, "timezone")), esc(report.ResetTimezoneName),
			esc(str(lang, "report_timezone")), esc(report.ReportTimezoneName),
		)
	}

	return fmt.Sprintf(`<!DOCTYPE html>
<html lang="%s">
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1.0"></head>
<body style="margin:0;padding:16px;background:#f1f5f9;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;">
  <div style="max-width:620px;margin:0 auto;background:#ffffff;border-radius:10px;overflow:hidden;box-shadow:0 2px 10px rgba(15,23,42,0.08);">
    <div style="background:%s;color:#ffffff;padding:18px 22px;">
      <div style="font-size:18px;font-weight:700;">%s &middot; %s</div>
      <div style="font-size:13px;opacity:0.9;margin-top:4px;">%s ~ %s (%s)</div>
    </div>
    <div style="padding:20px 22px;">
      <table style="width:100%%;border-collapse:collapse;font-size:13px;color:#475569;margin-bottom:12px;">
        <tr><td style="padding:3px 0;">%s</td><td style="text-align:right;font-weight:500;color:#0f172a;">%s</td></tr>
        <tr><td style="padding:3px 0;">%s</td><td style="text-align:right;font-weight:500;color:#0f172a;">%s</td></tr>
        %s
        <tr><td style="padding:3px 0;">%s</td><td style="text-align:right;font-weight:500;color:#0f172a;">%s</td></tr>
        <tr><td style="padding:3px 0;">%s</td><td style="text-align:right;font-weight:500;color:#0f172a;">%s</td></tr>
      </table>

      %s
      %s

      <table style="width:100%%;border-collapse:separate;border-spacing:8px 0;margin:14px -8px;">
        <tr>
          <td style="width:50%%;vertical-align:top;background:#f8fafc;border:1px solid #e2e8f0;border-radius:8px;padding:12px;">
            <div style="font-size:12px;color:#64748b;margin-bottom:6px;font-weight:600;">%s</div>
            <div style="font-size:20px;font-weight:700;color:#0f172a;margin-bottom:6px;">%.2f %s</div>
            <div style="font-size:12px;color:#475569;">RX: %.2f %s<br>TX: %.2f %s<br>%s: %.2f %s/d</div>
          </td>
          <td style="width:50%%;vertical-align:top;background:#f8fafc;border:1px solid #e2e8f0;border-radius:8px;padding:12px;">
            <div style="font-size:12px;color:#64748b;margin-bottom:6px;font-weight:600;">%s</div>
            <div style="font-size:20px;font-weight:700;color:#0f172a;margin-bottom:6px;">%.2f %s</div>
            <div style="font-size:12px;color:#475569;">RX: %.2f %s<br>TX: %.2f %s<br>%s: %s</div>
          </td>
        </tr>
      </table>

      %s
      %s
      %s
      %s

      <div style="margin-top:20px;padding-top:12px;border-top:1px solid #e2e8f0;font-size:11px;color:#94a3b8;">
        %s: %s
      </div>
    </div>
  </div>
</body>
</html>`,
		esc(lang),
		accent,
		esc(title), esc(report.ServerName),
		report.Cycle.StartDate, report.Cycle.EndDate, esc(report.ResetTimezoneName),
		esc(str(lang, "interfaces")), esc(strings.Join(report.Interfaces, ", ")),
		esc(str(lang, "cutoff")), displayDay,
		tzRowsHTML,
		esc(str(lang, "billing_mode")), esc(billingLabel(lang, report.BillingMode)),
		esc(str(lang, "progress")), esc(daysText),
		alertsHTML,
		quotaHTML,
		esc(str(lang, "section_cycle")),
		report.CycleBillable, u,
		report.CycleRx, u, report.CycleTx, u, esc(str(lang, "daily_avg")), report.DailyAvg, u,
		esc(daySection),
		report.ReportDayBillable, u,
		report.ReportDayRx, u, report.ReportDayTx, u, esc(str(lang, "dod")), esc(fmtDoD(report.DayOverDayPct)),
		ifaceHTML,
		recentHTML,
		prevHTML,
		tzNoteHTML,
		esc(str(lang, "generated_at")), esc(report.GeneratedAt.Format("2006-01-02 15:04:05 MST")),
	)
}

// FormatTelegramHTML renders a compact, mobile-friendly Telegram HTML message.
func FormatTelegramHTML(report analytics.TrafficReport, lang string) string {
	esc := html.EscapeString
	u := esc(report.TrafficUnit)
	title := str(lang, "report_daily")
	if isClosing(report) {
		title = str(lang, "report_closing")
	}

	icon := "📊"
	switch report.StatusLevel {
	case "warning":
		icon = "⚠️"
	case "critical":
		icon = "🚨"
	}

	displayDay := reportDisplayDay(report)
	daysText := fmt.Sprintf(str(lang, "days_fmt"), report.Cycle.ElapsedDays(), report.Cycle.TotalDays(), report.Cycle.RemainingDays())
	lines := []string{
		fmt.Sprintf("%s <b>%s | %s</b>", icon, esc(title), esc(report.ServerName)),
	}
	if hasSeparateReportTZ(report) {
		lines = append(lines,
			fmt.Sprintf("🌐 <code>%s</code>", esc(strings.Join(report.Interfaces, ", "))),
			fmt.Sprintf("🕒 %s: <code>%s</code>  ·  %s: <code>%s</code>",
				esc(str(lang, "timezone")), esc(report.ResetTimezoneName),
				esc(str(lang, "report_timezone")), esc(report.ReportTimezoneName)),
		)
	} else {
		lines = append(lines,
			fmt.Sprintf("🌐 <code>%s</code>  ·  🕒 <code>%s</code>", esc(strings.Join(report.Interfaces, ", ")), esc(report.ResetTimezoneName)),
		)
	}
	lines = append(lines, fmt.Sprintf("📅 %s ~ %s (%s)", report.Cycle.StartDate, report.Cycle.EndDate, esc(daysText)))

	if len(report.Alerts) > 0 {
		lines = append(lines, "", fmt.Sprintf("<b>🔔 %s</b>", esc(str(lang, "section_alerts"))))
		for _, alert := range report.Alerts {
			msg := alert.MessageEn
			if lang == "zh" {
				msg = alert.MessageZh
			}
			lines = append(lines, fmt.Sprintf("• %s", esc(msg)))
		}
	}

	if report.UsagePct != nil && report.RemainingQuota != nil && report.DailyBudgetRemaining != nil {
		bar := RenderProgressBar(*report.UsagePct, 10)
		projPart := fmt.Sprintf("%.2f %s", report.ProjectedTotal, u)
		if report.ProjectedPct != nil {
			projPart += fmt.Sprintf(" (%.1f%%)", *report.ProjectedPct)
		}
		lines = append(lines,
			"",
			fmt.Sprintf("<b>📈 %s</b>", esc(str(lang, "section_quota"))),
			fmt.Sprintf("<code>%s</code>", esc(bar)),
			fmt.Sprintf("• %s: <b>%.2f / %g %s</b>", esc(str(lang, "quota_usage")), report.CycleBillable, report.MonthlyLimit, u),
			fmt.Sprintf("• %s: %.2f %s (%s: %.2f %s/d)", esc(str(lang, "quota_remaining")), *report.RemainingQuota, u, esc(str(lang, "daily_budget")), *report.DailyBudgetRemaining, u),
			fmt.Sprintf("• %s: %s", esc(str(lang, "projected")), projPart),
		)
	}

	daySection := fmt.Sprintf(str(lang, "section_day"), displayDay)
	lines = append(lines,
		"",
		fmt.Sprintf("<b>📦 %s</b> (%s)", esc(str(lang, "section_cycle")), esc(billingLabel(lang, report.BillingMode))),
		fmt.Sprintf("• %s: <b>%.2f %s</b>  (%s: %.2f %s/d)", esc(str(lang, "billable")), report.CycleBillable, u, esc(str(lang, "daily_avg")), report.DailyAvg, u),
		fmt.Sprintf("• RX: %.2f %s  |  TX: %.2f %s", report.CycleRx, u, report.CycleTx, u),
		"",
		fmt.Sprintf("<b>📆 %s</b>", esc(daySection)),
		fmt.Sprintf("• %s: <b>%.2f %s</b> (%s: %s)", esc(str(lang, "billable")), report.ReportDayBillable, u, esc(str(lang, "dod")), esc(fmtDoD(report.DayOverDayPct))),
		fmt.Sprintf("• RX: %.2f %s  |  TX: %.2f %s", report.ReportDayRx, u, report.ReportDayTx, u),
	)

	if len(report.InterfaceSummaries) > 1 {
		ifaceRows := make([]string, 0, len(report.InterfaceSummaries))
		for _, i := range report.InterfaceSummaries {
			ifaceRows = append(ifaceRows, fmt.Sprintf("%-8s %6.2f / %6.2f (%6.2f)", i.Interface, i.Rx, i.Tx, i.Billable))
		}
		lines = append(lines,
			"",
			fmt.Sprintf("<b>🔌 %s (%s)</b>", esc(str(lang, "section_interfaces")), u),
			fmt.Sprintf("<pre>%s</pre>", esc(strings.Join(ifaceRows, "\n"))),
		)
	}

	if len(report.RecentDays) > 0 {
		dayRows := make([]string, 0, len(report.RecentDays))
		for _, d := range report.RecentDays {
			dayRows = append(dayRows, fmt.Sprintf("%s  ↓%6.2f  ↑%6.2f  =%6.2f", d.Day.FormatMonthDay(), d.Rx, d.Tx, d.Billable))
		}
		lines = append(lines,
			"",
			fmt.Sprintf("<b>🗓 %s (%s)</b>", esc(str(lang, "section_recent")), u),
			fmt.Sprintf("<pre>%s</pre>", esc(strings.Join(dayRows, "\n"))),
		)
	}

	if report.PrevCycleSummary != nil {
		prev := report.PrevCycleSummary
		pctPart := ""
		if prev.UsagePct != nil {
			pctPart = fmt.Sprintf(" (%.1f%%)", *prev.UsagePct)
		}
		lines = append(lines,
			"",
			fmt.Sprintf("<b>🧾 %s</b> (%s ~ %s)", esc(str(lang, "section_prev_cycle")), prev.Cycle.StartDate, prev.Cycle.EndDate),
			fmt.Sprintf("• %s: <b>%.2f %s%s</b> (RX %.2f / TX %.2f)", esc(str(lang, "billable")), prev.Billable, u, pctPart, prev.Rx, prev.Tx),
		)
	}

	if report.TimezonePrecision == "daily_approx" {
		lines = append(lines, fmt.Sprintf("\n<i>%s</i>", esc(str(lang, "tz_approx_note"))))
	}

	if !report.GeneratedAt.IsZero() {
		prefix := "\n"
		if report.TimezonePrecision == "daily_approx" {
			prefix = ""
		}
		lines = append(lines, fmt.Sprintf("%s<i>⏱ %s: %s</i>", prefix, esc(str(lang, "updated_at")), esc(report.GeneratedAt.Format("2006-01-02 15:04:05 MST"))))
	}

	return strings.Join(lines, "\n")
}

// FormatTelegramHelp renders a bilingual Telegram HTML help message listing interactive commands.
func FormatTelegramHelp(serverName, lang string) string {
	esc := html.EscapeString
	if lang == "en" {
		return strings.Join([]string{
			fmt.Sprintf("🤖 <b>vnStat Reporter | %s</b>", esc(serverName)),
			"",
			"<b>Available Commands</b>",
			"• /report — Get latest report (configured mode)",
			"• /today — Today's real-time traffic report",
			"• /yesterday — Yesterday's complete traffic report",
			"• /prev — Previous billing cycle closing summary",
			"• /anomaly — Run real-time traffic anomaly check",
			"• /help — Show this help message",
			"",
			"<i>Tip: Tap the Refresh button below any report to update it in place.</i>",
		}, "\n")
	}
	return strings.Join([]string{
		fmt.Sprintf("🤖 <b>vnStat Reporter | %s</b>", esc(serverName)),
		"",
		"<b>可用指令菜单</b>",
		"• /report — 获取最新流量报告（按当前默认口径）",
		"• /today — 查看今日实时流量统计",
		"• /yesterday — 查看昨日完整流量统计",
		"• /prev — 查看上一计费周期最终结单",
		"• /anomaly — 立即执行实时异常流量检测",
		"• /help — 查看指令帮助",
		"",
		"<i>提示：点击消息下方的「🔄 刷新」按钮可直接原地更新最新流量数据。</i>",
	}, "\n")
}
