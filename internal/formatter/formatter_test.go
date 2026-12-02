package formatter

import (
	"strings"
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/wade6716/vnstat-reporter/internal/analytics"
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
