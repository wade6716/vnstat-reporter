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
