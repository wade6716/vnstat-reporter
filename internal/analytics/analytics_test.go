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

func TestBuildReportDecoupledReportTimezoneAndMultiDayExactSingleDays(t *testing.T) {
	toronto, err := time.LoadLocation("America/Toronto")
	if err != nil {
		t.Fatalf("load America/Toronto: %v", err)
	}
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("load Asia/Shanghai: %v", err)
	}

	cfg := makeTestConfig(t)
	cfg.ResetDay = 22
	cfg.ResetTimezoneName = "America/Toronto"
	cfg.ResetTZ = toronto
	cfg.ReportTimezoneName = "Asia/Shanghai"
	cfg.ReportTZ = shanghai
	cfg.VnstatTZ = time.UTC
	cfg.TrendDays = 4

	// Decoy values in DailyRecords must be overridden by ExactSingleDays across all 4 days.
	dailyDecoy := map[billing.Date]vnstat.TrafficBytes{
		billing.NewDate(2026, time.December, 19): {Rx: 99 * gib, Tx: 0},
		billing.NewDate(2026, time.December, 20): {Rx: 99 * gib, Tx: 0},
		billing.NewDate(2026, time.December, 21): {Rx: 99 * gib, Tx: 0},
		billing.NewDate(2026, time.December, 22): {Rx: 99 * gib, Tx: 0},
		billing.NewDate(2026, time.December, 23): {Rx: 99 * gib, Tx: 0},
	}
	exactDays := map[billing.Date]vnstat.TrafficBytes{
		billing.NewDate(2026, time.December, 19): {Rx: 1 * gib, Tx: 1 * gib},
		billing.NewDate(2026, time.December, 20): {Rx: 2 * gib, Tx: 2 * gib},
		billing.NewDate(2026, time.December, 21): {Rx: 3 * gib, Tx: 3 * gib},
		billing.NewDate(2026, time.December, 22): {Rx: 4 * gib, Tx: 4 * gib},
		billing.NewDate(2026, time.December, 23): {Rx: 5 * gib, Tx: 5 * gib},
	}

	// Scenario A: Beijing 2026-12-22 08:00 (Toronto 2026-12-21 19:00) -> old cycle 11-22 ~ 12-21, ReportDay Dec 22.
	cycleA, err := billing.GetBillingCycle(billing.NewDate(2026, time.December, 21), 22)
	if err != nil {
		t.Fatalf("GetBillingCycle A: %v", err)
	}
	if cycleA.IsResetDay() {
		t.Fatalf("Scenario A must not be reset day yet")
	}
	ifaceA := vnstat.InterfaceTraffic{
		Interface:         "eth0",
		CycleTotal:        vnstat.TrafficBytes{Rx: 20 * gib, Tx: 10 * gib},
		DailyRecords:      dailyDecoy,
		ExactSingleDays:   exactDays,
		TimezonePrecision: "daily_approx",
	}
	genA := time.Date(2026, time.December, 22, 8, 0, 0, 0, shanghai)
	repA, err := BuildReportForDay(cfg, cycleA, billing.NewDate(2026, time.December, 22), []vnstat.InterfaceTraffic{ifaceA}, genA, "today", nil)
	if err != nil {
		t.Fatalf("BuildReportForDay A: %v", err)
	}
	if repA.ReportTimezoneName != "Asia/Shanghai" || !repA.ReportDay.Equal(billing.NewDate(2026, time.December, 22)) {
		t.Errorf("Scenario A report TZ/day = %s / %s, want Asia/Shanghai / 2026-12-22", repA.ReportTimezoneName, repA.ReportDay)
	}
	if math.Abs(repA.ReportDayBillable-8.0) > 1e-6 {
		t.Errorf("Scenario A ReportDayBillable = %f, want 8.0", repA.ReportDayBillable)
	}

	// Scenario B: Beijing 2026-12-23 08:00 (Toronto 2026-12-22 19:00) -> new cycle 12-22 ~ 01-21, ReportDay Dec 23.
	cycleB, err := billing.GetBillingCycle(billing.NewDate(2026, time.December, 22), 22)
	if err != nil {
		t.Fatalf("GetBillingCycle B: %v", err)
	}
	if !cycleB.IsResetDay() {
		t.Fatalf("Scenario B should be reset day in America/Toronto")
	}
	genB := time.Date(2026, time.December, 23, 8, 0, 0, 0, shanghai)
	repB, err := BuildReportForDay(cfg, cycleB, billing.NewDate(2026, time.December, 23), []vnstat.InterfaceTraffic{ifaceA}, genB, "today", nil)
	if err != nil {
		t.Fatalf("BuildReportForDay B: %v", err)
	}
	if !repB.ReportDay.Equal(billing.NewDate(2026, time.December, 23)) {
		t.Errorf("Scenario B ReportDay = %s, want 2026-12-23", repB.ReportDay)
	}
	if math.Abs(repB.ReportDayBillable-10.0) > 1e-6 {
		t.Errorf("Scenario B ReportDayBillable = %f, want 10.0", repB.ReportDayBillable)
	}
	// PrevDayBillable must reflect complete Beijing 2026-12-22 (8 GiB), and DoD = +25%.
	if repB.PrevDayBillable == nil || math.Abs(*repB.PrevDayBillable-8.0) > 1e-6 {
		t.Errorf("Scenario B PrevDayBillable = %v, want 8.0", repB.PrevDayBillable)
	}
	if repB.DayOverDayPct == nil || math.Abs(*repB.DayOverDayPct-25.0) > 1e-6 {
		t.Errorf("Scenario B DayOverDayPct = %v, want 25.0", repB.DayOverDayPct)
	}
	// RecentDays must contain all 4 days (Dec 23, 22, 21, 20) without truncating at cycle.StartDate (Dec 22),
	// and all 4 days must come from ExactSingleDays (10, 8, 6, 4 GiB), never dailyDecoy (99 GiB).
	if len(repB.RecentDays) != 4 {
		t.Fatalf("Scenario B len(RecentDays) = %d, want 4", len(repB.RecentDays))
	}
	wantRecent := []float64{10.0, 8.0, 6.0, 4.0}
	for i, want := range wantRecent {
		if math.Abs(repB.RecentDays[i].Billable-want) > 1e-6 {
			t.Errorf("RecentDays[%d] (%s) = %.2f, want %.2f", i, repB.RecentDays[i].Day, repB.RecentDays[i].Billable, want)
		}
	}

	// Backward compatibility: when ReportTZ == ResetTZ, reset day still truncates RecentDays at cycle.StartDate
	// and leaves PrevDayBillable == nil.
	cfgSame := cfg
	cfgSame.ReportTimezoneName = cfgSame.ResetTimezoneName
	cfgSame.ReportTZ = cfgSame.ResetTZ
	repSame, err := BuildReport(cfgSame, cycleB, []vnstat.InterfaceTraffic{ifaceA}, time.Date(2026, time.December, 22, 19, 0, 0, 0, toronto), "today", nil)
	if err != nil {
		t.Fatalf("BuildReport same TZ: %v", err)
	}
	if len(repSame.RecentDays) != 1 || repSame.PrevDayBillable != nil {
		t.Errorf("same-TZ reset day should truncate RecentDays (len=%d) and leave PrevDayBillable nil (%v)", len(repSame.RecentDays), repSame.PrevDayBillable)
	}
}
