package analytics

import (
	"math"
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/wade6716/vnstat-reporter/internal/billing"
	"github.com/wade6716/vnstat-reporter/internal/config"
	"github.com/wade6716/vnstat-reporter/internal/vnstat"
)

const gib int64 = 1024 * 1024 * 1024

func makeTestConfig(t *testing.T) config.Config {
	t.Helper()
	tz, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("load tz: %v", err)
	}
	return config.Config{
		ServerName:           "edge-hk-01",
		Interfaces:           []string{"eth0"},
		VnstatBin:            "vnstat",
		ResetDay:             1,
		ResetTimezoneName:    "Asia/Shanghai",
		ResetTZ:              tz,
		VnstatTZ:             tz,
		ReportMode:           "today",
		SendPrevCycleOnReset: true,
		MonthlyLimit:         100.0,
		BillingMode:          "both",
		TrafficUnit:          "GiB",
		AlertThresholds:      []float64{80.0, 95.0, 100.0},
		DailySurgeMultiplier: 3.0,
		DailySurgeMin:        5.0,
		TrendDays:            7,
		ReportLang:           "zh",
		NotifyChannels:       []string{"email"},
	}
}

func TestBillingModes(t *testing.T) {
	tb := vnstat.TrafficBytes{Rx: 30, Tx: 70}
	cases := map[string]int64{
		"both": 100,
		"max":  70,
		"tx":   70,
		"rx":   30,
	}
	for mode, want := range cases {
		got, err := BillableBytes(tb, mode)
		if err != nil {
			t.Fatalf("BillableBytes(%q): %v", mode, err)
		}
		if got != want {
			t.Errorf("BillableBytes(%q) = %d, want %d", mode, got, want)
		}
	}
}

func TestQuotaAlertsAndSurgeDetection(t *testing.T) {
	cfg := makeTestConfig(t)
	cycle, err := billing.GetBillingCycle(billing.NewDate(2026, time.December, 10), 1)
	if err != nil {
		t.Fatalf("GetBillingCycle: %v", err)
	}

	daily := map[billing.Date]vnstat.TrafficBytes{
		billing.NewDate(2026, time.December, 1):  {Rx: 2 * gib, Tx: 2 * gib},
		billing.NewDate(2026, time.December, 2):  {Rx: 2 * gib, Tx: 2 * gib},
		billing.NewDate(2026, time.December, 9):  {Rx: 3 * gib, Tx: 3 * gib},
		billing.NewDate(2026, time.December, 10): {Rx: 40 * gib, Tx: 40 * gib},
	}
	var total vnstat.TrafficBytes
	for _, tb := range daily {
		total = total.Add(tb)
	}
	iface := vnstat.InterfaceTraffic{
		Interface:         "eth0",
		CycleTotal:        total,
		DailyRecords:      daily,
		ExactSingleDays:   map[billing.Date]vnstat.TrafficBytes{},
		TimezonePrecision: "exact",
	}

	gen := time.Date(2026, time.December, 10, 23, 55, 0, 0, cfg.ResetTZ)
	report, err := BuildReport(cfg, cycle, []vnstat.InterfaceTraffic{iface}, gen, "today", nil)
	if err != nil {
		t.Fatalf("BuildReport: %v", err)
	}

	if math.Abs(report.CycleBillable-94.0) > 1e-6 {
		t.Errorf("CycleBillable = %f, want 94.0", report.CycleBillable)
	}
	codes := make(map[string]bool)
	for _, a := range report.Alerts {
		codes[a.Code] = true
	}
	if !codes["quota_threshold"] || !codes["daily_surge"] {
		t.Errorf("expected quota_threshold and daily_surge alerts, got %+v", report.Alerts)
	}
	if report.StatusLevel != "warning" {
		t.Errorf("StatusLevel = %q, want warning", report.StatusLevel)
	}

	// Exceed 95% -> critical
	daily[billing.NewDate(2026, time.December, 10)] = vnstat.TrafficBytes{Rx: 45 * gib, Tx: 45 * gib}
	var total2 vnstat.TrafficBytes
	for _, tb := range daily {
		total2 = total2.Add(tb)
	}
	iface2 := vnstat.InterfaceTraffic{
		Interface:         "eth0",
		CycleTotal:        total2,
		DailyRecords:      daily,
		ExactSingleDays:   map[billing.Date]vnstat.TrafficBytes{},
		TimezonePrecision: "exact",
	}
	report2, err := BuildReport(cfg, cycle, []vnstat.InterfaceTraffic{iface2}, gen, "today", nil)
	if err != nil {
		t.Fatalf("BuildReport2: %v", err)
	}
	if report2.StatusLevel != "critical" {
		t.Errorf("StatusLevel = %q, want critical", report2.StatusLevel)
	}
	if report2.RemainingQuota == nil || *report2.RemainingQuota != 0.0 {
		t.Errorf("RemainingQuota = %v, want 0.0", report2.RemainingQuota)
	}
}
