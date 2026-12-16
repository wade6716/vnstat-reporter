package formatter

import (
	"fmt"
	"html"
	"strings"
	"time"

	"github.com/wade6716/vnstat-reporter/internal/anomaly"
)

var anomalyI18n = map[string]map[string]string{
	"zh": {
		"title_alert":          "异常流量告警",
		"title_recovery":       "流量恢复正常",
		"tag_warning":          "[异常告警]",
		"tag_critical":         "[严重告警]",
		"tag_escalated":        "[告警升级]",
		"tag_recovery":         "[已恢复]",
		"window_label":         "检测窗口",
		"in_progress":          "进行中",
		"granularity":          "数据粒度",
		"gran_5m":              "5 分钟级",
		"gran_1h":              "小时级",
		"fallback_note":        "（vnStat 无 5 分钟数据，已自动回退小时级）",
		"section_trigger":      "触发详情",
		"section_current":      "当前时段流量",
		"section_baseline":     "平时流量基线",
		"section_cycle_impact": "当前周期配额影响",
		"section_recovery":     "异常事件汇总",
		"section_recent_win":   "近期时段趋势",
		"section_ifaces":       "分网卡明细",
		"avg_rate":             "平均速率",
		"median":               "历史中位数",
		"mean":                 "历史均值",
		"p90":                  "历史 P90",
		"ratio":                "较平时倍率",
		"samples":              "历史样本",
		"samples_fmt":          "近 %d 小时 / %d 个窗口",
		"threshold":            "触发阈值",
		"abs_limit":            "绝对硬上限",
		"col_window":           "时段",
		"col_ratio":            "倍率",
		"col_share":            "占比",
		"incident_start":       "异常开始",
		"incident_duration":    "持续时长",
		"incident_peak":        "期间峰值",
		"incident_alerts":      "累计告警次数",
		"reason_baseline":      "窗口流量 %.2f %s 达到平时中位数（%.2f %s）的 %s，超过阈值 %.2f %s",
		"reason_baseline_zero": "窗口流量 %.2f %s 超过最低触发门槛 %.2f %s（平时基线接近 0）",
		"reason_abs":           "窗口流量 %.2f %s 超过绝对流量硬上限 %.2f %s",
		"reason_escalated":     "冷却期内异常进一步升级（上次告警流量 %.2f %s -> 当前 %.2f %s）",
		"reason_reminder":      "异常流量仍在持续（已持续 %s，冷却期满复提醒）",
		"reason_recovery":      "窗口流量已回落至 %.2f %s（低于阈值 %.2f %s 的 80%% 安全水位）",
		"diag_title":           "异常流量检测诊断",
		"diag_status":          "检测结论",
		"diag_ok":              "正常（未触发告警）",
		"diag_suppressed":      "异常持续中（处于冷却期内，已抑制重复告警）",
		"diag_pending":         "首次异常待确认（未达到连续命中次数）",
		"diag_hysteresis":      "流量回落中（仍处于 80%–100% 防抖回滞区间，暂不发送恢复通知）",
		"diag_no_data":         "跳过：vnStat 暂无可用时间序列数据",
		"diag_stale":           "跳过：vnStat 最新数据已陈旧，请检查 vnstatd 服务状态",
		"diag_insufficient":    "冷启动观察中：历史样本不足（%d/%d），暂未启用基线倍率判定",
	},
	"en": {
		"title_alert":          "Traffic Anomaly Alert",
		"title_recovery":       "Traffic Returned to Normal",
		"tag_warning":          "[ANOMALY]",
		"tag_critical":         "[CRITICAL]",
		"tag_escalated":        "[ESCALATED]",
		"tag_recovery":         "[RESOLVED]",
		"window_label":         "Window",
		"in_progress":          "in-progress",
		"granularity":          "Granularity",
		"gran_5m":              "5-minute",
		"gran_1h":              "Hourly",
		"fallback_note":        " (no 5-minute data in vnStat; auto-fallback to hourly)",
		"section_trigger":      "Trigger Details",
		"section_current":      "Current Window",
		"section_baseline":     "Usual Baseline",
		"section_cycle_impact": "Billing Cycle Impact",
		"section_recovery":     "Incident Summary",
		"section_recent_win":   "Recent Window Trend",
		"section_ifaces":       "Per-Interface Breakdown",
		"avg_rate":             "Avg Rate",
		"median":               "Median",
		"mean":                 "Mean",
		"p90":                  "P90",
		"ratio":                "Ratio vs Median",
		"samples":              "Baseline Window",
		"samples_fmt":          "Past %dh / %d windows",
		"threshold":            "Trigger Threshold",
		"abs_limit":            "Hard Cap",
		"col_window":           "Window",
		"col_ratio":            "Ratio",
		"col_share":            "Share",
		"incident_start":       "Started At",
		"incident_duration":    "Duration",
		"incident_peak":        "Peak Traffic",
		"incident_alerts":      "Alerts Sent",
		"reason_baseline":      "Window traffic %.2f %s is %s of median baseline (%.2f %s), exceeding threshold %.2f %s",
		"reason_baseline_zero": "Window traffic %.2f %s exceeded minimum threshold %.2f %s (baseline near 0)",
		"reason_abs":           "Window traffic %.2f %s exceeded absolute hard cap %.2f %s",
		"reason_escalated":     "Incident escalated during cooldown (previous alert %.2f %s -> current %.2f %s)",
		"reason_reminder":      "Anomaly still ongoing (duration %s, cooldown reminder)",
		"reason_recovery":      "Window traffic returned to %.2f %s (below 80%% of threshold %.2f %s)",
		"diag_title":           "Traffic Anomaly Check",
		"diag_status":          "Result",
		"diag_ok":              "OK (no anomaly detected)",
		"diag_suppressed":      "Ongoing anomaly (suppressed within cooldown window)",
		"diag_pending":         "Initial spike observed (awaiting consecutive hit confirmation)",
		"diag_hysteresis":      "Traffic subsiding (within 80%-100% hysteresis band; recovery held)",
		"diag_no_data":         "Skipped: no time-series buckets returned by vnStat",
		"diag_stale":           "Skipped: vnStat data is stale; please check vnstatd",
		"diag_insufficient":    "Warming up: insufficient baseline samples (%d/%d) for multiplier check",
	},
}

func aStr(lang, key string) string {
	table, ok := anomalyI18n[lang]
	if !ok {
		table = anomalyI18n["zh"]
	}
	return table[key]
}

func formatWindowRange(w anomaly.WindowSample, loc *time.Location, lang string) string {
	if loc == nil {
		loc = time.UTC
	}
	s := w.StartUTC.In(loc)
	e := w.EndUTC.In(loc)
	var base string
	if s.Year() == e.Year() && s.Month() == e.Month() && s.Day() == e.Day() {
		base = fmt.Sprintf("%s %s~%s %s", s.Format("2006-01-02"), s.Format("15:04"), e.Format("15:04"), s.Format("MST"))
	} else {
		base = fmt.Sprintf("%s~%s %s", s.Format("01-02 15:04"), e.Format("01-02 15:04"), e.Format("MST"))
	}
	if w.InProgress {
		return fmt.Sprintf("%s (%s)", base, aStr(lang, "in_progress"))
	}
	return base
}

func formatShortWindowRange(w anomaly.WindowSample, loc *time.Location) string {
	if loc == nil {
		loc = time.UTC
	}
	s := w.StartUTC.In(loc)
	e := w.EndUTC.In(loc)
	suffix := ""
	if w.InProgress {
		suffix = "*"
	}
	return fmt.Sprintf("%s-%s%s", s.Format("15:04"), e.Format("15:04"), suffix)
}

func formatRatio(ratio *float64) string {
	if ratio == nil {
		return "N/A"
	}
	return fmt.Sprintf("%.1fx", *ratio)
}

func formatAvgRate(w anomaly.WindowSample, unit string) string {
	mbps := w.AvgBitsPerSec() / 1_000_000.0
	if unit == "GiB" {
		mibps := w.AvgBytesPerSec() / (1024.0 * 1024.0)
		return fmt.Sprintf("%.1f Mbps (%.2f MiB/s)", mbps, mibps)
	}
	mbpsBytes := w.AvgBytesPerSec() / (1000.0 * 1000.0)
	return fmt.Sprintf("%.1f Mbps (%.2f MB/s)", mbps, mbpsBytes)
}

func anomalyReasonLines(event anomaly.AlertEvent, lang string) []string {
	eval := event.Evaluation
	u := eval.TrafficUnit
	var reasons []string

	if event.Action == anomaly.ActionRecovery {
		reasons = append(reasons, fmt.Sprintf(
			aStr(lang, "reason_recovery"),
			eval.CurrentWindow.Billable, u, eval.EffectiveLimit, u,
		))
		return reasons
	}

	if eval.BaselineTriggered {
		thresh := eval.MinTraffic
		if eval.BaselineThreshold != nil {
			thresh = *eval.BaselineThreshold
		}
		if eval.BaselineMedian > 0 && eval.CurrentWindow.Ratio != nil {
			reasons = append(reasons, fmt.Sprintf(
				aStr(lang, "reason_baseline"),
				eval.CurrentWindow.Billable, u,
				eval.BaselineMedian, u,
				formatRatio(eval.CurrentWindow.Ratio),
				thresh, u,
			))
		} else {
			reasons = append(reasons, fmt.Sprintf(
				aStr(lang, "reason_baseline_zero"),
				eval.CurrentWindow.Billable, u,
				thresh, u,
			))
		}
	}
	if eval.AbsLimitTriggered {
		reasons = append(reasons, fmt.Sprintf(
			aStr(lang, "reason_abs"),
			eval.CurrentWindow.Billable, u,
			eval.AbsLimit, u,
		))
	}
	if event.Reason == "escalated" && event.LastAlertTraffic != nil {
		reasons = append(reasons, fmt.Sprintf(
			aStr(lang, "reason_escalated"),
			*event.LastAlertTraffic, u,
			eval.CurrentWindow.Billable, u,
		))
	}
	if event.Reason == "cooldown_reminder" {
		reasons = append(reasons, fmt.Sprintf(
			aStr(lang, "reason_reminder"),
			anomaly.FormatDurationCompact(event.IncidentDuration),
		))
	}
	return reasons
}

// FormatAnomalySubject formats a concise subject line for anomaly alerts and recovery emails.
func FormatAnomalySubject(event anomaly.AlertEvent, lang string) string {
	eval := event.Evaluation
	u := eval.TrafficUnit
	winStr := anomaly.FormatDurationCompact(eval.Window)

	if event.Action == anomaly.ActionRecovery {
		durStr := anomaly.FormatDurationCompact(event.IncidentDuration)
		if lang == "zh" {
			return fmt.Sprintf(
				"%s 【%s】%s 近%s %.2f %s (持续 %s)",
				aStr(lang, "tag_recovery"), aStr(lang, "title_recovery"),
				eval.ServerName, winStr, eval.CurrentWindow.Billable, u, durStr,
			)
		}
		return fmt.Sprintf(
			"%s [%s] %s %s: %.2f %s (duration %s)",
			aStr(lang, "tag_recovery"), aStr(lang, "title_recovery"),
			eval.ServerName, winStr, eval.CurrentWindow.Billable, u, durStr,
		)
	}

	tag := aStr(lang, "tag_warning")
	if event.Reason == "escalated" {
		tag = aStr(lang, "tag_escalated")
	} else if eval.Level == "critical" {
		tag = aStr(lang, "tag_critical")
	}

	detail := ""
	if eval.CurrentWindow.Ratio != nil {
		if lang == "zh" {
			detail = fmt.Sprintf(" (基线 %s)", formatRatio(eval.CurrentWindow.Ratio))
		} else {
			detail = fmt.Sprintf(" (%s baseline)", formatRatio(eval.CurrentWindow.Ratio))
		}
	} else if eval.AbsLimitTriggered {
		if lang == "zh" {
			detail = fmt.Sprintf(" (超上限 %.2f %s)", eval.AbsLimit, u)
		} else {
			detail = fmt.Sprintf(" (cap %.2f %s)", eval.AbsLimit, u)
		}
	}

	if lang == "zh" {
		return fmt.Sprintf(
			"%s 【%s】%s 近%s %.2f %s%s",
			tag, aStr(lang, "title_alert"),
			eval.ServerName, winStr, eval.CurrentWindow.Billable, u, detail,
		)
	}
	return fmt.Sprintf(
		"%s [%s] %s %s: %.2f %s%s",
		tag, aStr(lang, "title_alert"),
		eval.ServerName, winStr, eval.CurrentWindow.Billable, u, detail,
	)
}

func granularityText(eval anomaly.Evaluation, lang string) string {
	g := aStr(lang, "gran_5m")
	if eval.Granularity == "1h" {
		g = aStr(lang, "gran_1h")
	}
	if eval.FallbackToHourly {
		g += aStr(lang, "fallback_note")
	}
	return g
}

// FormatAnomalyPlainText renders a plain-text anomaly alert or recovery notification.
func FormatAnomalyPlainText(event anomaly.AlertEvent, lang string) string {
	eval := event.Evaluation
	u := eval.TrafficUnit
	sep := strings.Repeat("-", 48)

	title := aStr(lang, "title_alert")
	if event.Action == anomaly.ActionRecovery {
		title = aStr(lang, "title_recovery")
	}

	lines := []string{
		fmt.Sprintf("%s - %s", title, eval.ServerName),
		strings.Repeat("=", 48),
		fmt.Sprintf("%s: %s", str(lang, "server"), eval.ServerName),
		fmt.Sprintf("%s: %s", str(lang, "interfaces"), strings.Join(eval.Interfaces, ", ")),
		fmt.Sprintf("%s: %s (%s)", aStr(lang, "window_label"), formatWindowRange(eval.CurrentWindow, eval.DisplayTZ(), lang), anomaly.FormatDurationCompact(eval.Window)),
		fmt.Sprintf("%s: %s", aStr(lang, "granularity"), granularityText(eval, lang)),
		fmt.Sprintf("%s: %s", str(lang, "billing_mode"), billingLabel(lang, eval.BillingMode)),
	}

	reasons := anomalyReasonLines(event, lang)
	if len(reasons) > 0 {
		lines = append(lines, "", fmt.Sprintf("[!] %s", aStr(lang, "section_trigger")), sep)
		for _, r := range reasons {
			lines = append(lines, fmt.Sprintf("  * %s", r))
		}
	}

	lines = append(lines,
		"",
		aStr(lang, "section_current"),
		sep,
		fmt.Sprintf("  %s: %.2f %s", str(lang, "billable"), eval.CurrentWindow.Billable, u),
		fmt.Sprintf("  %s: %.2f %s | %s: %.2f %s", str(lang, "rx"), eval.CurrentWindow.Rx, u, str(lang, "tx"), eval.CurrentWindow.Tx, u),
		fmt.Sprintf("  %s: %s", aStr(lang, "avg_rate"), formatAvgRate(eval.CurrentWindow, u)),
		"",
		aStr(lang, "section_baseline"),
		sep,
		fmt.Sprintf("  %s: %s", aStr(lang, "samples"), fmt.Sprintf(aStr(lang, "samples_fmt"), eval.BaselineHours, eval.BaselineSamples)),
		fmt.Sprintf("  %s: %.2f %s | %s: %.2f %s | %s: %.2f %s",
			aStr(lang, "median"), eval.BaselineMedian, u,
			aStr(lang, "mean"), eval.BaselineMean, u,
			aStr(lang, "p90"), eval.BaselineP90, u,
		),
		fmt.Sprintf("  %s: %s", aStr(lang, "ratio"), formatRatio(eval.CurrentWindow.Ratio)),
	)
	if eval.EffectiveLimit > 0 {
		lines = append(lines, fmt.Sprintf("  %s: %.2f %s", aStr(lang, "threshold"), eval.EffectiveLimit, u))
	}
	if eval.AbsLimit > 0 {
		lines = append(lines, fmt.Sprintf("  %s: %.2f %s", aStr(lang, "abs_limit"), eval.AbsLimit, u))
	}

	if event.Action == anomaly.ActionRecovery || event.AlertCount > 1 {
		lines = append(lines,
			"",
			aStr(lang, "section_recovery"),
			sep,
			fmt.Sprintf("  %s: %s", aStr(lang, "incident_start"), event.IncidentStart.Format("2006-01-02 15:04:05 MST")),
			fmt.Sprintf("  %s: %s", aStr(lang, "incident_duration"), anomaly.FormatDurationCompact(event.IncidentDuration)),
			fmt.Sprintf("  %s: %.2f %s", aStr(lang, "incident_peak"), event.PeakTraffic, u),
			fmt.Sprintf("  %s: %d", aStr(lang, "incident_alerts"), event.AlertCount),
		)
	}

	if eval.CycleContext != nil {
		cc := eval.CycleContext
		pctPart := ""
		if cc.UsagePct != nil {
			pctPart = fmt.Sprintf(" (%.1f%% / %g %s)", *cc.UsagePct, cc.MonthlyLimit, u)
		}
		lines = append(lines,
			"",
			aStr(lang, "section_cycle_impact"),
			sep,
			fmt.Sprintf("  %s: %s ~ %s", str(lang, "cycle"), cc.CycleStart, cc.CycleEnd),
			fmt.Sprintf("  %s: %.2f %s%s", str(lang, "billable"), cc.CycleBillable, u, pctPart),
		)
	}

	if len(eval.InterfaceUsages) > 1 {
		lines = append(lines, "", aStr(lang, "section_ifaces"), sep)
		lines = append(lines, fmt.Sprintf("  %-12s %10s %10s %10s %7s", str(lang, "col_iface"), "RX", "TX", str(lang, "billable"), aStr(lang, "col_share")))
		for _, item := range eval.InterfaceUsages {
			lines = append(lines, fmt.Sprintf(
				"  %-12s %7.2f %s %7.2f %s %7.2f %s %6.1f%%",
				item.Interface, item.Rx, u, item.Tx, u, item.Billable, u, item.SharePct,
			))
		}
	}

	if len(eval.RecentWindows) > 0 {
		lines = append(lines, "", aStr(lang, "section_recent_win"), sep)
		lines = append(lines, fmt.Sprintf("  %-13s %10s %10s %10s %7s", aStr(lang, "col_window"), "RX", "TX", str(lang, "billable"), aStr(lang, "col_ratio")))
		for _, w := range eval.RecentWindows {
			mark := " "
			if w.Anomalous {
				mark = "!"
			}
			lines = append(lines, fmt.Sprintf(
				"%s %-13s %7.2f %s %7.2f %s %7.2f %s %7s",
				mark, formatShortWindowRange(w, eval.DisplayTZ()), w.Rx, u, w.Tx, u, w.Billable, u, formatRatio(w.Ratio),
			))
		}
	}

	lines = append(lines,
		"",
		sep,
		fmt.Sprintf("%s: %s", str(lang, "generated_at"), eval.EvaluatedAt.Format("2006-01-02 15:04:05 MST")),
	)
	return strings.Join(lines, "\n")
}

// FormatAnomalyHTMLEmail renders a responsive inline-styled HTML email for anomaly alerts and recoveries.
func FormatAnomalyHTMLEmail(event anomaly.AlertEvent, lang string) string {
	esc := html.EscapeString
	eval := event.Evaluation
	u := esc(eval.TrafficUnit)

	title := aStr(lang, "title_alert")
	accent, badgeBg, badgeFg := "#b45309", "#fffbeb", "#92400e"
	if event.Action == anomaly.ActionRecovery {
		title = aStr(lang, "title_recovery")
		accent, badgeBg, badgeFg = "#0f766e", "#ecfdf5", "#065f46"
	} else if eval.Level == "critical" || event.Reason == "escalated" {
		accent, badgeBg, badgeFg = "#b91c1c", "#fef2f2", "#991b1b"
	}

	reasonsHTML := ""
	reasons := anomalyReasonLines(event, lang)
	if len(reasons) > 0 {
		var items strings.Builder
		for _, r := range reasons {
			fmt.Fprintf(&items, "<li style='margin:4px 0;'>%s</li>", esc(r))
		}
		reasonsHTML = fmt.Sprintf(
			"<div style='background:%s;border-left:4px solid %s;color:%s;padding:12px 16px;border-radius:6px;margin:16px 0;'>"+
				"<strong>%s</strong>"+
				"<ul style='margin:6px 0 0 18px;padding:0;'>%s</ul></div>",
			badgeBg, accent, badgeFg, esc(aStr(lang, "section_trigger")), items.String(),
		)
	}

	incidentHTML := ""
	if event.Action == anomaly.ActionRecovery || event.AlertCount > 1 {
		incidentHTML = fmt.Sprintf(`
        <div style="margin:16px 0;padding:12px 16px;background:#f8fafc;border:1px solid #cbd5e1;border-radius:8px;font-size:13px;color:#334155;">
          <div style="font-weight:600;color:#0f172a;margin-bottom:6px;">%s</div>
          <table style="width:100%%;border-collapse:collapse;font-size:13px;">
            <tr><td style="padding:3px 0;">%s</td><td style="text-align:right;">%s</td></tr>
            <tr><td style="padding:3px 0;">%s</td><td style="text-align:right;font-weight:600;">%s</td></tr>
            <tr><td style="padding:3px 0;">%s</td><td style="text-align:right;font-weight:600;">%.2f %s</td></tr>
            <tr><td style="padding:3px 0;">%s</td><td style="text-align:right;">%d</td></tr>
          </table>
        </div>`,
			esc(aStr(lang, "section_recovery")),
			esc(aStr(lang, "incident_start")), esc(event.IncidentStart.Format("2006-01-02 15:04:05 MST")),
			esc(aStr(lang, "incident_duration")), esc(anomaly.FormatDurationCompact(event.IncidentDuration)),
			esc(aStr(lang, "incident_peak")), event.PeakTraffic, u,
			esc(aStr(lang, "incident_alerts")), event.AlertCount,
		)
	}

	cycleHTML := ""
	if eval.CycleContext != nil {
		cc := eval.CycleContext
		pctPart := ""
		if cc.UsagePct != nil {
			pctPart = fmt.Sprintf(" (%.1f%% / %g %s)", *cc.UsagePct, cc.MonthlyLimit, u)
		}
		cycleHTML = fmt.Sprintf(`
        <div style="margin:16px 0;padding:12px 16px;background:#f8fafc;border:1px solid #e2e8f0;border-radius:8px;font-size:13px;color:#334155;">
          <div style="font-weight:600;color:#0f172a;margin-bottom:4px;">%s</div>
          <div>%s: %s ~ %s</div>
          <div>%s: <strong>%.2f %s%s</strong></div>
        </div>`,
			esc(aStr(lang, "section_cycle_impact")),
			esc(str(lang, "cycle")), esc(cc.CycleStart), esc(cc.CycleEnd),
			esc(str(lang, "billable")), cc.CycleBillable, u, esc(pctPart),
		)
	}

	ifaceHTML := ""
	if len(eval.InterfaceUsages) > 1 {
		var rows strings.Builder
		for _, item := range eval.InterfaceUsages {
			fmt.Fprintf(&rows,
				"<tr>"+
					"<td style='padding:6px 8px;border-bottom:1px solid #e2e8f0;'>%s</td>"+
					"<td style='padding:6px 8px;border-bottom:1px solid #e2e8f0;text-align:right;'>%.2f %s</td>"+
					"<td style='padding:6px 8px;border-bottom:1px solid #e2e8f0;text-align:right;'>%.2f %s</td>"+
					"<td style='padding:6px 8px;border-bottom:1px solid #e2e8f0;text-align:right;font-weight:600;'>%.2f %s</td>"+
					"<td style='padding:6px 8px;border-bottom:1px solid #e2e8f0;text-align:right;'>%.1f%%</td>"+
					"</tr>",
				esc(item.Interface), item.Rx, u, item.Tx, u, item.Billable, u, item.SharePct,
			)
		}
		ifaceHTML = fmt.Sprintf(`
        <h3 style="font-size:14px;color:#1e293b;margin:18px 0 8px;">%s</h3>
        <table style="width:100%%;border-collapse:collapse;font-size:13px;color:#334155;">
          <thead>
            <tr style="background:#f1f5f9;">
              <th style="padding:6px 8px;text-align:left;">%s</th>
              <th style="padding:6px 8px;text-align:right;">RX</th>
              <th style="padding:6px 8px;text-align:right;">TX</th>
              <th style="padding:6px 8px;text-align:right;">%s</th>
              <th style="padding:6px 8px;text-align:right;">%s</th>
            </tr>
          </thead>
          <tbody>%s</tbody>
        </table>`,
			esc(aStr(lang, "section_ifaces")), esc(str(lang, "col_iface")), esc(str(lang, "billable")), esc(aStr(lang, "col_share")), rows.String(),
		)
	}

	recentHTML := ""
	if len(eval.RecentWindows) > 0 {
		var rows strings.Builder
		for _, w := range eval.RecentWindows {
			rowStyle := ""
			if w.Anomalous {
				rowStyle = fmt.Sprintf("background:%s;color:%s;font-weight:600;", badgeBg, badgeFg)
			}
			fmt.Fprintf(&rows,
				"<tr style='%s'>"+
					"<td style='padding:6px 8px;border-bottom:1px solid #e2e8f0;'>%s</td>"+
					"<td style='padding:6px 8px;border-bottom:1px solid #e2e8f0;text-align:right;'>%.2f %s</td>"+
					"<td style='padding:6px 8px;border-bottom:1px solid #e2e8f0;text-align:right;'>%.2f %s</td>"+
					"<td style='padding:6px 8px;border-bottom:1px solid #e2e8f0;text-align:right;font-weight:600;'>%.2f %s</td>"+
					"<td style='padding:6px 8px;border-bottom:1px solid #e2e8f0;text-align:right;'>%s</td>"+
					"</tr>",
				rowStyle,
				esc(formatShortWindowRange(w, eval.DisplayTZ())),
				w.Rx, u, w.Tx, u, w.Billable, u, esc(formatRatio(w.Ratio)),
			)
		}
		recentHTML = fmt.Sprintf(`
        <h3 style="font-size:14px;color:#1e293b;margin:18px 0 8px;">%s</h3>
        <table style="width:100%%;border-collapse:collapse;font-size:13px;color:#334155;">
          <thead>
            <tr style="background:#f1f5f9;">
              <th style="padding:6px 8px;text-align:left;">%s</th>
              <th style="padding:6px 8px;text-align:right;">RX</th>
              <th style="padding:6px 8px;text-align:right;">TX</th>
              <th style="padding:6px 8px;text-align:right;">%s</th>
              <th style="padding:6px 8px;text-align:right;">%s</th>
            </tr>
          </thead>
          <tbody>%s</tbody>
        </table>`,
			esc(aStr(lang, "section_recent_win")), esc(aStr(lang, "col_window")), esc(str(lang, "billable")), esc(aStr(lang, "col_ratio")), rows.String(),
		)
	}

	threshLine := ""
	if eval.EffectiveLimit > 0 {
		threshLine = fmt.Sprintf("<br>%s: %.2f %s", esc(aStr(lang, "threshold")), eval.EffectiveLimit, u)
	}

	return fmt.Sprintf(`<!DOCTYPE html>
<html lang="%s">
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1.0"></head>
<body style="margin:0;padding:16px;background:#f1f5f9;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;">
  <div style="max-width:620px;margin:0 auto;background:#ffffff;border-radius:10px;overflow:hidden;box-shadow:0 2px 10px rgba(15,23,42,0.08);">
    <div style="background:%s;color:#ffffff;padding:18px 22px;">
      <div style="font-size:18px;font-weight:700;">%s &middot; %s</div>
      <div style="font-size:13px;opacity:0.92;margin-top:4px;">%s (%s)</div>
    </div>
    <div style="padding:20px 22px;">
      <table style="width:100%%;border-collapse:collapse;font-size:13px;color:#475569;margin-bottom:12px;">
        <tr><td style="padding:3px 0;">%s</td><td style="text-align:right;font-weight:500;color:#0f172a;">%s</td></tr>
        <tr><td style="padding:3px 0;">%s</td><td style="text-align:right;font-weight:500;color:#0f172a;">%s</td></tr>
        <tr><td style="padding:3px 0;">%s</td><td style="text-align:right;font-weight:500;color:#0f172a;">%s</td></tr>
      </table>

      %s

      <table style="width:100%%;border-collapse:separate;border-spacing:8px 0;margin:14px -8px;">
        <tr>
          <td style="width:50%%;vertical-align:top;background:#f8fafc;border:1px solid #e2e8f0;border-radius:8px;padding:12px;">
            <div style="font-size:12px;color:#64748b;margin-bottom:6px;font-weight:600;">%s</div>
            <div style="font-size:20px;font-weight:700;color:%s;margin-bottom:6px;">%.2f %s</div>
            <div style="font-size:12px;color:#475569;">RX: %.2f %s<br>TX: %.2f %s<br>%s: %s</div>
          </td>
          <td style="width:50%%;vertical-align:top;background:#f8fafc;border:1px solid #e2e8f0;border-radius:8px;padding:12px;">
            <div style="font-size:12px;color:#64748b;margin-bottom:6px;font-weight:600;">%s</div>
            <div style="font-size:20px;font-weight:700;color:#0f172a;margin-bottom:6px;">%.2f %s</div>
            <div style="font-size:12px;color:#475569;">%s: %s<br>%s: %.2f %s &middot; P90: %.2f %s%s</div>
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
		esc(title), esc(eval.ServerName),
		esc(formatWindowRange(eval.CurrentWindow, eval.DisplayTZ(), lang)), esc(anomaly.FormatDurationCompact(eval.Window)),
		esc(str(lang, "interfaces")), esc(strings.Join(eval.Interfaces, ", ")),
		esc(aStr(lang, "granularity")), esc(granularityText(eval, lang)),
		esc(str(lang, "billing_mode")), esc(billingLabel(lang, eval.BillingMode)),
		reasonsHTML,
		esc(aStr(lang, "section_current")),
		accent, eval.CurrentWindow.Billable, u,
		eval.CurrentWindow.Rx, u, eval.CurrentWindow.Tx, u,
		esc(aStr(lang, "avg_rate")), esc(formatAvgRate(eval.CurrentWindow, u)),
		esc(aStr(lang, "section_baseline")),
		eval.BaselineMedian, u,
		esc(aStr(lang, "ratio")), esc(formatRatio(eval.CurrentWindow.Ratio)),
		esc(aStr(lang, "mean")), eval.BaselineMean, u, eval.BaselineP90, u, threshLine,
		incidentHTML,
		cycleHTML,
		ifaceHTML,
		recentHTML,
		esc(str(lang, "generated_at")), esc(eval.EvaluatedAt.Format("2006-01-02 15:04:05 MST")),
	)
}

// FormatAnomalyTelegramHTML renders a compact mobile-friendly Telegram HTML message for anomaly alerts and recoveries.
func FormatAnomalyTelegramHTML(event anomaly.AlertEvent, lang string) string {
	esc := html.EscapeString
	eval := event.Evaluation
	u := esc(eval.TrafficUnit)

	icon := "⚠️"
	title := aStr(lang, "title_alert")
	if event.Action == anomaly.ActionRecovery {
		icon = "✅"
		title = aStr(lang, "title_recovery")
	} else if eval.Level == "critical" || event.Reason == "escalated" {
		icon = "🚨"
	}

	lines := []string{
		fmt.Sprintf("%s <b>%s | %s</b>", icon, esc(title), esc(eval.ServerName)),
		fmt.Sprintf("🌐 <code>%s</code>  ·  ⏱ <code>%s</code>", esc(strings.Join(eval.Interfaces, ", ")), esc(anomaly.FormatDurationCompact(eval.Window))),
		fmt.Sprintf("🕒 %s", esc(formatWindowRange(eval.CurrentWindow, eval.DisplayTZ(), lang))),
	}

	reasons := anomalyReasonLines(event, lang)
	if len(reasons) > 0 {
		lines = append(lines, "", fmt.Sprintf("<b>🔔 %s</b>", esc(aStr(lang, "section_trigger"))))
		for _, r := range reasons {
			lines = append(lines, fmt.Sprintf("• %s", esc(r)))
		}
	}

	lines = append(lines,
		"",
		fmt.Sprintf("<b>📊 %s</b>", esc(aStr(lang, "section_current"))),
		fmt.Sprintf("• %s: <b>%.2f %s</b> (%s: %s)", esc(str(lang, "billable")), eval.CurrentWindow.Billable, u, esc(aStr(lang, "ratio")), esc(formatRatio(eval.CurrentWindow.Ratio))),
		fmt.Sprintf("• RX: %.2f %s  |  TX: %.2f %s", eval.CurrentWindow.Rx, u, eval.CurrentWindow.Tx, u),
		fmt.Sprintf("• %s: %s", esc(aStr(lang, "avg_rate")), esc(formatAvgRate(eval.CurrentWindow, u))),
		"",
		fmt.Sprintf("<b>📏 %s</b> (%s)", esc(aStr(lang, "section_baseline")), esc(fmt.Sprintf(aStr(lang, "samples_fmt"), eval.BaselineHours, eval.BaselineSamples))),
		fmt.Sprintf("• %s: <b>%.2f %s</b>  |  %s: %.2f %s  |  P90: %.2f %s",
			esc(aStr(lang, "median")), eval.BaselineMedian, u,
			esc(aStr(lang, "mean")), eval.BaselineMean, u,
			eval.BaselineP90, u,
		),
	)
	if eval.EffectiveLimit > 0 {
		lines = append(lines, fmt.Sprintf("• %s: %.2f %s", esc(aStr(lang, "threshold")), eval.EffectiveLimit, u))
	}

	if event.Action == anomaly.ActionRecovery || event.AlertCount > 1 {
		lines = append(lines,
			"",
			fmt.Sprintf("<b>🧾 %s</b>", esc(aStr(lang, "section_recovery"))),
			fmt.Sprintf("• %s: %s (%s)", esc(aStr(lang, "incident_duration")), esc(anomaly.FormatDurationCompact(event.IncidentDuration)), esc(event.IncidentStart.Format("01-02 15:04"))),
			fmt.Sprintf("• %s: <b>%.2f %s</b>  |  %s: %d", esc(aStr(lang, "incident_peak")), event.PeakTraffic, u, esc(aStr(lang, "incident_alerts")), event.AlertCount),
		)
	}

	if eval.CycleContext != nil {
		cc := eval.CycleContext
		pctPart := ""
		if cc.UsagePct != nil {
			pctPart = fmt.Sprintf(" (%.1f%% / %g %s)", *cc.UsagePct, cc.MonthlyLimit, u)
		}
		lines = append(lines,
			"",
			fmt.Sprintf("<b>📦 %s</b>: <b>%.2f %s%s</b>", esc(aStr(lang, "section_cycle_impact")), cc.CycleBillable, u, esc(pctPart)),
		)
	}

	if len(eval.InterfaceUsages) > 1 {
		ifaceRows := make([]string, 0, len(eval.InterfaceUsages))
		for _, item := range eval.InterfaceUsages {
			ifaceRows = append(ifaceRows, fmt.Sprintf("%-8s %6.2f (%4.1f%%)", item.Interface, item.Billable, item.SharePct))
		}
		lines = append(lines,
			"",
			fmt.Sprintf("<b>🔌 %s (%s)</b>", esc(aStr(lang, "section_ifaces")), u),
			fmt.Sprintf("<pre>%s</pre>", esc(strings.Join(ifaceRows, "\n"))),
		)
	}

	if len(eval.RecentWindows) > 0 {
		rows := make([]string, 0, len(eval.RecentWindows))
		for _, w := range eval.RecentWindows {
			flag := " "
			if w.Anomalous {
				flag = "!"
			}
			rows = append(rows, fmt.Sprintf("%s%s  =%6.2f  %5s", flag, formatShortWindowRange(w, eval.DisplayTZ()), w.Billable, formatRatio(w.Ratio)))
		}
		lines = append(lines,
			"",
			fmt.Sprintf("<b>📈 %s (%s)</b>", esc(aStr(lang, "section_recent_win")), u),
			fmt.Sprintf("<pre>%s</pre>", esc(strings.Join(rows, "\n"))),
		)
	}

	if !eval.EvaluatedAt.IsZero() {
		lines = append(lines, fmt.Sprintf("\n<i>⏱ %s: %s</i>", esc(str(lang, "updated_at")), esc(eval.EvaluatedAt.Format("2006-01-02 15:04:05 MST"))))
	}

	return strings.Join(lines, "\n")
}

// FormatAnomalyDiagnosticTelegramHTML renders an interactive Telegram HTML diagnostic summary
// for the /anomaly command and its inline refresh button.
func FormatAnomalyDiagnosticTelegramHTML(event anomaly.AlertEvent, lang string) string {
	if event.Action == anomaly.ActionAlert || event.Action == anomaly.ActionRecovery {
		return FormatAnomalyTelegramHTML(event, lang)
	}

	esc := html.EscapeString
	eval := event.Evaluation
	u := esc(eval.TrafficUnit)

	var statusMsg string
	icon := "✅"
	switch event.Reason {
	case "no_data":
		icon = "ℹ️"
		statusMsg = aStr(lang, "diag_no_data")
	case "stale_data":
		icon = "⚠️"
		statusMsg = aStr(lang, "diag_stale")
	case "suppressed":
		icon = "⚠️"
		statusMsg = aStr(lang, "diag_suppressed")
	case "pending_hits":
		icon = "⚠️"
		statusMsg = aStr(lang, "diag_pending")
	case "hysteresis_hold":
		icon = "⚠️"
		statusMsg = aStr(lang, "diag_hysteresis")
	default:
		if eval.SkippedReason == "insufficient_samples" {
			icon = "ℹ️"
			statusMsg = fmt.Sprintf(aStr(lang, "diag_insufficient"), eval.BaselineSamples, eval.MinSamples)
		} else {
			statusMsg = aStr(lang, "diag_ok")
		}
	}

	lines := []string{
		fmt.Sprintf("%s <b>%s | %s</b>", icon, esc(aStr(lang, "diag_title")), esc(eval.ServerName)),
		fmt.Sprintf("🌐 <code>%s</code>  ·  ⏱ <code>%s</code>", esc(strings.Join(eval.Interfaces, ", ")), esc(anomaly.FormatDurationCompact(eval.Window))),
		fmt.Sprintf("• %s: <b>%s</b>", esc(aStr(lang, "diag_status")), esc(statusMsg)),
	}

	if eval.SkippedReason != "no_data" && eval.SkippedReason != "stale_data" {
		lines = append(lines,
			fmt.Sprintf("🕒 %s", esc(formatWindowRange(eval.CurrentWindow, eval.DisplayTZ(), lang))),
			"",
			fmt.Sprintf("<b>📊 %s</b>", esc(aStr(lang, "section_current"))),
			fmt.Sprintf("• %s: <b>%.2f %s</b> (%s: %s)", esc(str(lang, "billable")), eval.CurrentWindow.Billable, u, esc(aStr(lang, "ratio")), esc(formatRatio(eval.CurrentWindow.Ratio))),
			fmt.Sprintf("• RX: %.2f %s  |  TX: %.2f %s", eval.CurrentWindow.Rx, u, eval.CurrentWindow.Tx, u),
			fmt.Sprintf("• %s: %s", esc(aStr(lang, "avg_rate")), esc(formatAvgRate(eval.CurrentWindow, u))),
			"",
			fmt.Sprintf("<b>📏 %s</b> (%s)", esc(aStr(lang, "section_baseline")), esc(fmt.Sprintf(aStr(lang, "samples_fmt"), eval.BaselineHours, eval.BaselineSamples))),
			fmt.Sprintf("• %s: <b>%.2f %s</b>  |  %s: %.2f %s  |  P90: %.2f %s",
				esc(aStr(lang, "median")), eval.BaselineMedian, u,
				esc(aStr(lang, "mean")), eval.BaselineMean, u,
				eval.BaselineP90, u,
			),
		)
		if eval.EffectiveLimit > 0 {
			lines = append(lines, fmt.Sprintf("• %s: %.2f %s", esc(aStr(lang, "threshold")), eval.EffectiveLimit, u))
		}
		if len(eval.RecentWindows) > 0 {
			rows := make([]string, 0, len(eval.RecentWindows))
			for _, w := range eval.RecentWindows {
				flag := " "
				if w.Anomalous {
					flag = "!"
				}
				rows = append(rows, fmt.Sprintf("%s%s  =%6.2f  %5s", flag, formatShortWindowRange(w, eval.DisplayTZ()), w.Billable, formatRatio(w.Ratio)))
			}
			lines = append(lines,
				"",
				fmt.Sprintf("<b>📈 %s (%s)</b>", esc(aStr(lang, "section_recent_win")), u),
				fmt.Sprintf("<pre>%s</pre>", esc(strings.Join(rows, "\n"))),
			)
		}
	}

	if !eval.EvaluatedAt.IsZero() {
		lines = append(lines, fmt.Sprintf("\n<i>⏱ %s: %s</i>", esc(str(lang, "updated_at")), esc(eval.EvaluatedAt.Format("2006-01-02 15:04:05 MST"))))
	}

	return strings.Join(lines, "\n")
}

// FormatAnomalyCheckDiagnostic renders a concise diagnostic output for `--check-anomaly --dry-run`
// when no alert or recovery notification would be sent.
func FormatAnomalyCheckDiagnostic(event anomaly.AlertEvent, lang string) string {
	eval := event.Evaluation
	u := eval.TrafficUnit
	sep := strings.Repeat("-", 48)

	var statusMsg string
	switch event.Reason {
	case "no_data":
		statusMsg = aStr(lang, "diag_no_data")
	case "stale_data":
		statusMsg = aStr(lang, "diag_stale")
	case "suppressed":
		statusMsg = aStr(lang, "diag_suppressed")
	case "pending_hits":
		statusMsg = aStr(lang, "diag_pending")
	case "hysteresis_hold":
		statusMsg = aStr(lang, "diag_hysteresis")
	default:
		if eval.SkippedReason == "insufficient_samples" {
			statusMsg = fmt.Sprintf(aStr(lang, "diag_insufficient"), eval.BaselineSamples, eval.MinSamples)
		} else {
			statusMsg = aStr(lang, "diag_ok")
		}
	}

	lines := []string{
		fmt.Sprintf("%s - %s", aStr(lang, "diag_title"), eval.ServerName),
		strings.Repeat("=", 48),
		fmt.Sprintf("%s: %s", aStr(lang, "diag_status"), statusMsg),
		fmt.Sprintf("%s: %s", str(lang, "interfaces"), strings.Join(eval.Interfaces, ", ")),
	}

	if eval.SkippedReason != "no_data" && eval.SkippedReason != "stale_data" {
		lines = append(lines,
			fmt.Sprintf("%s: %s (%s)", aStr(lang, "window_label"), formatWindowRange(eval.CurrentWindow, eval.DisplayTZ(), lang), anomaly.FormatDurationCompact(eval.Window)),
			fmt.Sprintf("%s: %s", aStr(lang, "granularity"), granularityText(eval, lang)),
			"",
			aStr(lang, "section_current"),
			sep,
			fmt.Sprintf("  %s: %.2f %s (RX: %.2f %s | TX: %.2f %s)", str(lang, "billable"), eval.CurrentWindow.Billable, u, eval.CurrentWindow.Rx, u, eval.CurrentWindow.Tx, u),
			fmt.Sprintf("  %s: %s", aStr(lang, "avg_rate"), formatAvgRate(eval.CurrentWindow, u)),
			"",
			aStr(lang, "section_baseline"),
			sep,
			fmt.Sprintf("  %s: %s", aStr(lang, "samples"), fmt.Sprintf(aStr(lang, "samples_fmt"), eval.BaselineHours, eval.BaselineSamples)),
			fmt.Sprintf("  %s: %.2f %s | %s: %.2f %s | %s: %.2f %s",
				aStr(lang, "median"), eval.BaselineMedian, u,
				aStr(lang, "mean"), eval.BaselineMean, u,
				aStr(lang, "p90"), eval.BaselineP90, u,
			),
			fmt.Sprintf("  %s: %s", aStr(lang, "ratio"), formatRatio(eval.CurrentWindow.Ratio)),
		)
		if eval.EffectiveLimit > 0 {
			lines = append(lines, fmt.Sprintf("  %s: %.2f %s", aStr(lang, "threshold"), eval.EffectiveLimit, u))
		}
	}

	lines = append(lines,
		"",
		sep,
		fmt.Sprintf("%s: %s", str(lang, "generated_at"), eval.EvaluatedAt.Format("2006-01-02 15:04:05 MST")),
	)
	return strings.Join(lines, "\n")
}
