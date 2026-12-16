package formatter

import (
	"strings"
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/wade6716/vnstat-reporter/internal/analytics"
	"github.com/wade6716/vnstat-reporter/internal/anomaly"
	"github.com/wade6716/vnstat-reporter/internal/billing"
	"github.com/wade6716/vnstat-reporter/internal/config"
	"github.com/wade6716/vnstat-reporter/internal/vnstat"
)

const gib int64 = 1024 * 1024 * 1024

func TestFormattersBilingualAndHTMLEscaping(t *testing.T) {
	tz, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("load tz: %v", err)
	}

	cfg := config.Config{
		ServerName:           "<script>prod&01</script>",
		Interfaces:           []string{"eth0", "wg0"},
		VnstatBin:            "vnstat",
		ResetDay:             1,
		ResetTimezoneName:    "Asia/Shanghai",
		ResetTZ:              tz,
		VnstatTZ:             tz,
		ReportMode:           "today",
		SendPrevCycleOnReset: true,
		MonthlyLimit:         500.0,
		BillingMode:          "both",
		TrafficUnit:          "GiB",
		AlertThresholds:      []float64{80.0, 95.0, 100.0},
		DailySurgeMultiplier: 3.0,
		DailySurgeMin:        5.0,
		TrendDays:            7,
		ReportLang:           "zh",
		NotifyChannels:       []string{"email"},
	}

	cycle, err := billing.GetBillingCycle(billing.NewDate(2026, time.December, 1), 1)
	if err != nil {
		t.Fatalf("GetBillingCycle: %v", err)
	}
	prevCycle := billing.GetPreviousBillingCycle(cycle)

	iface1 := vnstat.InterfaceTraffic{
		Interface:  "eth0",
		CycleTotal: vnstat.TrafficBytes{Rx: 10 * gib, Tx: 20 * gib},
		DailyRecords: map[billing.Date]vnstat.TrafficBytes{
			billing.NewDate(2026, time.December, 1): {Rx: 10 * gib, Tx: 20 * gib},
		},
		ExactSingleDays:   map[billing.Date]vnstat.TrafficBytes{},
		TimezonePrecision: "daily_approx",
	}
	iface2 := vnstat.InterfaceTraffic{
		Interface:  "wg0",
		CycleTotal: vnstat.TrafficBytes{Rx: 5 * gib, Tx: 5 * gib},
		DailyRecords: map[billing.Date]vnstat.TrafficBytes{
			billing.NewDate(2026, time.December, 1): {Rx: 5 * gib, Tx: 5 * gib},
		},
		ExactSingleDays:   map[billing.Date]vnstat.TrafficBytes{},
		TimezonePrecision: "exact",
	}

	prevSummary, err := analytics.BuildPrevCycleSummary(prevCycle, []vnstat.InterfaceTraffic{iface1}, cfg)
	if err != nil {
		t.Fatalf("BuildPrevCycleSummary: %v", err)
	}

	gen := time.Date(2026, time.December, 1, 9, 0, 0, 0, tz)
	report, err := analytics.BuildReport(cfg, cycle, []vnstat.InterfaceTraffic{iface1, iface2}, gen, "today", prevSummary)
	if err != nil {
		t.Fatalf("BuildReport: %v", err)
	}

	for _, lang := range []string{"zh", "en"} {
		subj := FormatSubject(report, lang)
		plain := FormatPlainText(report, lang)
		htmlOut := FormatHTMLEmail(report, lang)
		tgOut := FormatTelegramHTML(report, lang)

		if !strings.Contains(plain, "40.00") || !strings.Contains(plain, "eth0") || !strings.Contains(plain, "wg0") || !strings.Contains(plain, "2026-11-01") {
			t.Errorf("plain(%s) missing expected fields:\n%s", lang, plain)
		}
		if len(subj) <= 10 {
			t.Errorf("subj(%s) unexpectedly short: %q", lang, subj)
		}
		if strings.Contains(htmlOut, "<script>") || !strings.Contains(htmlOut, "&lt;script&gt;prod&amp;01&lt;/script&gt;") {
			t.Errorf("htmlOut(%s) failed HTML escaping", lang)
		}
		if strings.Contains(tgOut, "<script>") || !strings.Contains(tgOut, "&lt;script&gt;prod&amp;01&lt;/script&gt;") {
			t.Errorf("tgOut(%s) failed HTML escaping", lang)
		}
	}
}

func TestAnomalyFormattersBilingualAndEscaping(t *testing.T) {
	tz, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("load tz: %v", err)
	}

	ratio := 8.5
	thresh := 4.0
	pct := 62.5
	winStart := time.Date(2026, time.December, 7, 6, 0, 0, 0, time.UTC)
	winEnd := winStart.Add(15 * time.Minute)
	sample := anomaly.WindowSample{
		StartUTC:  winStart,
		EndUTC:    winEnd,
		Elapsed:   15 * time.Minute,
		RxBytes:   2 * gib,
		TxBytes:   5 * gib,
		BillBytes: 7 * gib,
		Rx:        2.0,
		Tx:        5.0,
		Total:     7.0,
		Billable:  7.0,
		Ratio:     &ratio,
		Anomalous: true,
	}

	eval := anomaly.Evaluation{
		ServerName:        "<b>edge&01</b>",
		Interfaces:        []string{"eth0", "wg0"},
		ResetTimezoneName: "Asia/Shanghai",
		ResetTZ:           tz,
		EvaluatedAt:       winEnd.In(tz),
		BillingMode:       "both",
		TrafficUnit:       "GiB",
		UnitDivisor:       gib,
		Granularity:       "5m",
		Window:            15 * time.Minute,
		BaselineHours:     24,
		CurrentWindow:     sample,
		BaselineSamples:   48,
		BaselineMedian:    0.82,
		BaselineMean:      0.95,
		BaselineP90:       1.40,
		BaselineThreshold: &thresh,
		EffectiveLimit:    4.0,
		Multiplier:        5.0,
		MinTraffic:        1.0,
		Triggered:         true,
		BaselineTriggered: true,
		Level:             "warning",
		InterfaceUsages: []anomaly.InterfaceWindowUsage{
			{Interface: "eth0", Rx: 1.5, Tx: 4.5, Billable: 6.0, SharePct: 85.7},
			{Interface: "wg0", Rx: 0.5, Tx: 0.5, Billable: 1.0, SharePct: 14.3},
		},
		RecentWindows: []anomaly.WindowSample{sample},
		CycleContext: &anomaly.CycleContext{
			CycleStart:    "2026-12-01",
			CycleEnd:      "2026-12-31",
			CycleBillable: 625.0,
			MonthlyLimit:  1000.0,
			UsagePct:      &pct,
		},
	}

	alertEv := anomaly.AlertEvent{
		Action:        anomaly.ActionAlert,
		Reason:        "new_anomaly",
		Evaluation:    eval,
		IncidentStart: winEnd.In(tz),
		PeakTraffic:   7.0,
		AlertCount:    1,
	}

	recEv := anomaly.AlertEvent{
		Action:           anomaly.ActionRecovery,
		Reason:           "recovery",
		Evaluation:       eval,
		IncidentStart:    winStart.In(tz),
		IncidentDuration: 35 * time.Minute,
		PeakTraffic:      9.5,
		AlertCount:       2,
	}

	for _, lang := range []string{"zh", "en"} {
		for _, ev := range []anomaly.AlertEvent{alertEv, recEv} {
			subj := FormatAnomalySubject(ev, lang)
			plain := FormatAnomalyPlainText(ev, lang)
			htmlOut := FormatAnomalyHTMLEmail(ev, lang)
			tgOut := FormatAnomalyTelegramHTML(ev, lang)

			if len(subj) < 10 {
				t.Errorf("subject too short (%s/%s): %q", lang, ev.Action, subj)
			}
			if !strings.Contains(plain, "7.00 GiB") || !strings.Contains(plain, "eth0") || !strings.Contains(plain, "wg0") {
				t.Errorf("plain(%s/%s) missing key data:\n%s", lang, ev.Action, plain)
			}
			if strings.Contains(htmlOut, "<b>edge&01</b>") || !strings.Contains(htmlOut, "&lt;b&gt;edge&amp;01&lt;/b&gt;") {
				t.Errorf("htmlOut(%s/%s) failed HTML escaping", lang, ev.Action)
			}
			if strings.Contains(tgOut, "<b>edge&01</b>") || !strings.Contains(tgOut, "&lt;b&gt;edge&amp;01&lt;/b&gt;") {
				t.Errorf("tgOut(%s/%s) failed HTML escaping", lang, ev.Action)
			}
		}

		diag := FormatAnomalyCheckDiagnostic(anomaly.AlertEvent{Action: anomaly.ActionNone, Reason: "normal", Evaluation: eval}, lang)
		if !strings.Contains(diag, "7.00 GiB") {
			t.Errorf("diagnostic(%s) missing traffic info:\n%s", lang, diag)
		}
	}
}

func TestDualTimezoneFormattingAndHourlyDaysNote(t *testing.T) {
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("load Asia/Shanghai: %v", err)
	}

	cycle, err := billing.GetBillingCycle(billing.NewDate(2026, time.December, 22), 22)
	if err != nil {
		t.Fatalf("GetBillingCycle: %v", err)
	}
	reportDay := billing.NewDate(2026, time.December, 23)
	dod := 25.0

	dualReport := analytics.TrafficReport{
		ServerName:         "ca-vps-01",
		Interfaces:         []string{"eth0"},
		Cycle:              cycle,
		ResetTimezoneName:  "America/Toronto",
		ReportTimezoneName: "Asia/Shanghai",
		ReportDay:          reportDay,
		GeneratedAt:        time.Date(2026, time.December, 23, 8, 0, 0, 0, shanghai),
		ReportMode:         "today",
		BillingMode:        "both",
		TrafficUnit:        "GiB",
		UnitDivisor:        gib,
		CycleRx:            60,
		CycleTx:            40,
		CycleTotal:         100,
		CycleBillable:      100,
		ReportDayRx:        30,
		ReportDayTx:        18,
		ReportDayBillable:  48,
		DayOverDayPct:      &dod,
		DailyAvg:           100,
		StatusLevel:        "ok",
		TimezonePrecision:  "daily_approx",
		RecentDays: []analytics.DailySummary{
			{Day: reportDay, Rx: 30, Tx: 18, Billable: 48},
			{Day: billing.NewDate(2026, time.December, 22), Rx: 20, Tx: 18.4, Billable: 38.4},
		},
	}

	for _, lang := range []string{"zh", "en"} {
		subj := FormatSubject(dualReport, lang)
		plain := FormatPlainText(dualReport, lang)
		htmlOut := FormatHTMLEmail(dualReport, lang)
		tgOut := FormatTelegramHTML(dualReport, lang)

		if !strings.Contains(subj, "2026-12-23") {
			t.Errorf("subject(%s) expected ReportDay 2026-12-23, got %q", lang, subj)
		}
		for name, out := range map[string]string{"plain": plain, "html": htmlOut, "telegram": tgOut} {
			if !strings.Contains(out, "2026-12-23") {
				t.Errorf("%s(%s) missing ReportDay 2026-12-23:\n%s", name, lang, out)
			}
			if !strings.Contains(out, "America/Toronto") || !strings.Contains(out, "Asia/Shanghai") {
				t.Errorf("%s(%s) missing dual timezone names:\n%s", name, lang, out)
			}
			if !strings.Contains(out, "HourlyDays 35") || strings.Contains(out, "HourlyHours") {
				t.Errorf("%s(%s) must use 'HourlyDays 35' and never 'HourlyHours':\n%s", name, lang, out)
			}
		}
		if lang == "zh" && (!strings.Contains(plain, "重置时区: America/Toronto") || !strings.Contains(plain, "统计时区: Asia/Shanghai")) {
			t.Errorf("plain(zh) missing dual timezone labels:\n%s", plain)
		}
		if lang == "en" && (!strings.Contains(plain, "Reset Timezone: America/Toronto") || !strings.Contains(plain, "Report Timezone: Asia/Shanghai")) {
			t.Errorf("plain(en) missing dual timezone labels:\n%s", plain)
		}
	}

	// Single-timezone mode must keep single timezone line without Report Timezone row.
	singleReport := dualReport
	singleReport.ReportTimezoneName = "America/Toronto"
	if plainSingle := FormatPlainText(singleReport, "zh"); strings.Contains(plainSingle, "统计时区") {
		t.Errorf("single-TZ plain output should not render 统计时区:\n%s", plainSingle)
	}
	if htmlSingle := FormatHTMLEmail(singleReport, "en"); strings.Contains(htmlSingle, "Report Timezone") {
		t.Errorf("single-TZ HTML output should not render Report Timezone:\n%s", htmlSingle)
	}
}

func TestTelegramHelpAndAnomalyDiagnosticHTML(t *testing.T) {
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("load Asia/Shanghai: %v", err)
	}

	helpZh := FormatTelegramHelp("<b>node&1</b>", "zh")
	helpEn := FormatTelegramHelp("<b>node&1</b>", "en")
	for _, cmd := range []string{"/report", "/today", "/yesterday", "/prev", "/anomaly", "/help"} {
		if !strings.Contains(helpZh, cmd) || !strings.Contains(helpEn, cmd) {
			t.Errorf("help missing command %s", cmd)
		}
	}
	if strings.Contains(helpZh, "<b>node&1</b>") || !strings.Contains(helpZh, "&lt;b&gt;node&amp;1&lt;/b&gt;") {
		t.Errorf("helpZh failed HTML escaping: %s", helpZh)
	}

	eval := anomaly.Evaluation{
		ServerName:        "edge-01",
		Interfaces:        []string{"eth0"},
		ResetTimezoneName: "UTC",
		ResetTZ:           time.UTC,
		ReportTZ:          shanghai,
		EvaluatedAt:       time.Date(2026, time.December, 16, 10, 30, 0, 0, shanghai),
		TrafficUnit:       "GiB",
		UnitDivisor:       gib,
		Granularity:       "5m",
		Window:            15 * time.Minute,
		BaselineHours:     24,
		BaselineSamples:   24,
		BaselineMedian:    0.5,
		BaselineMean:      0.55,
		BaselineP90:       0.8,
		EffectiveLimit:    2.5,
		CurrentWindow: anomaly.WindowSample{
			StartUTC:  time.Date(2026, time.December, 16, 2, 15, 0, 0, time.UTC),
			EndUTC:    time.Date(2026, time.December, 16, 2, 30, 0, 0, time.UTC),
			Elapsed:   15 * time.Minute,
			BillBytes: gib / 2,
			Billable:  0.5,
		},
	}

	diagZh := FormatAnomalyDiagnosticTelegramHTML(anomaly.AlertEvent{Action: anomaly.ActionNone, Reason: "normal", Evaluation: eval}, "zh")
	diagEn := FormatAnomalyDiagnosticTelegramHTML(anomaly.AlertEvent{Action: anomaly.ActionNone, Reason: "normal", Evaluation: eval}, "en")
	if !strings.Contains(diagZh, "更新时间: 2026-12-16 10:30:00 CST") || !strings.Contains(diagZh, "0.50 GiB") {
		t.Errorf("diagZh missing expected fields:\n%s", diagZh)
	}
	if !strings.Contains(diagEn, "Updated: 2026-12-16 10:30:00 CST") || !strings.Contains(diagEn, "OK (no anomaly detected)") {
		t.Errorf("diagEn missing expected fields:\n%s", diagEn)
	}
}
