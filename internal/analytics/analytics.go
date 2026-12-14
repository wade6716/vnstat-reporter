// Package analytics computes traffic metrics, quota forecasts, and anomaly alerts.
package analytics

import (
	"fmt"
	"math"
	"time"

	"github.com/wade6716/vnstat-reporter/internal/billing"
	"github.com/wade6716/vnstat-reporter/internal/config"
	"github.com/wade6716/vnstat-reporter/internal/vnstat"
)

// BillableBytes calculates billable bytes according to the configured provider billing mode.
func BillableBytes(tb vnstat.TrafficBytes, billingMode string) (int64, error) {
	switch billingMode {
	case "both":
		return tb.Rx + tb.Tx, nil
	case "max":
		if tb.Rx >= tb.Tx {
			return tb.Rx, nil
		}
		return tb.Tx, nil
	case "tx":
		return tb.Tx, nil
	case "rx":
		return tb.Rx, nil
	default:
		return 0, fmt.Errorf("unsupported billing_mode: %q", billingMode)
	}
}

// BytesToUnit converts raw bytes into the configured display unit.
func BytesToUnit(value int64, divisor int64) float64 {
	return float64(value) / float64(divisor)
}

// AlertItem represents a single threshold or traffic surge alert.
type AlertItem struct {
	Level     string // "warning" or "critical"
	Code      string // "quota_threshold" or "daily_surge"
	MessageZh string
	MessageEn string
}

// DailySummary holds a single day's converted RX, TX, and billable traffic.
type DailySummary struct {
	Day      billing.Date
	Rx       float64
	Tx       float64
	Billable float64
}

// InterfaceSummary holds a single interface's converted cycle RX, TX, and billable traffic.
type InterfaceSummary struct {
	Interface string
	Rx        float64
	Tx        float64
	Billable  float64
}

// PrevCycleSummary holds a compact closing summary for the previous billing cycle.
type PrevCycleSummary struct {
	Cycle    billing.BillingCycle
	Rx       float64
	Tx       float64
	Total    float64
	Billable float64
	UsagePct *float64
}

// TrafficReport contains all computed metrics, trends, forecasts, and alerts.
type TrafficReport struct {
	ServerName         string
	Interfaces         []string
	Cycle              billing.BillingCycle
	ResetTimezoneName  string
	ReportTimezoneName string
	ReportDay          billing.Date
	GeneratedAt        time.Time
	ReportMode         string // "today", "yesterday", "prev_cycle"
	BillingMode        string
	TrafficUnit        string
	UnitDivisor        int64

	CycleRx       float64
	CycleTx       float64
	CycleTotal    float64
	CycleBillable float64

	ReportDayRx       float64
	ReportDayTx       float64
	ReportDayBillable float64
	PrevDayBillable   *float64
	DayOverDayPct     *float64

	DailyAvg             float64
	MonthlyLimit         float64
	UsagePct             *float64
	RemainingQuota       *float64
	DailyBudgetRemaining *float64
	ProjectedTotal       float64
	ProjectedPct         *float64

	Alerts             []AlertItem
	StatusLevel        string // "ok", "warning", "critical"
	RecentDays         []DailySummary
	InterfaceSummaries []InterfaceSummary
	TimezonePrecision  string // "exact", "hourly_exact", "daily_approx"
	PrevCycleSummary   *PrevCycleSummary
}

func combinePrecision(results []vnstat.InterfaceTraffic) string {
	for _, r := range results {
		if r.TimezonePrecision == "daily_approx" {
			return "daily_approx"
		}
	}
	for _, r := range results {
		if r.TimezonePrecision == "hourly_exact" {
			return "hourly_exact"
		}
	}
	return "exact"
}

func floatPtr(v float64) *float64 {
	return &v
}

// BuildPrevCycleSummary builds a compact closing summary for the previous billing cycle.
func BuildPrevCycleSummary(
	prevCycle billing.BillingCycle,
	ifaceResults []vnstat.InterfaceTraffic,
	cfg config.Config,
) (*PrevCycleSummary, error) {
	divisor := cfg.UnitDivisor()
	var totalTB vnstat.TrafficBytes
	for _, item := range ifaceResults {
		totalTB = totalTB.Add(item.CycleTotal)
	}
	billBytes, err := BillableBytes(totalTB, cfg.BillingMode)
	if err != nil {
		return nil, err
	}

	rx := BytesToUnit(totalTB.Rx, divisor)
	tx := BytesToUnit(totalTB.Tx, divisor)
	total := BytesToUnit(totalTB.Total(), divisor)
	billable := BytesToUnit(billBytes, divisor)

	var usagePct *float64
	if cfg.MonthlyLimit > 0 {
		usagePct = floatPtr((billable / cfg.MonthlyLimit) * 100.0)
	}

	return &PrevCycleSummary{
		Cycle:    prevCycle,
		Rx:       rx,
		Tx:       tx,
		Total:    total,
		Billable: billable,
		UsagePct: usagePct,
	}, nil
}

// BuildReport computes all metrics, trends, forecasts, and alerts for a traffic report.
func BuildReport(
	cfg config.Config,
	cycle billing.BillingCycle,
	ifaceResults []vnstat.InterfaceTraffic,
	generatedAt time.Time,
	reportMode string,
	prevCycleSummary *PrevCycleSummary,
) (TrafficReport, error) {
	reportDay := cycle.ReferenceDate
	if cfg.HasSeparateReportTimezone() && reportMode != "prev_cycle" && !generatedAt.IsZero() {
		reportDay = billing.ResolveReportDate(generatedAt.In(cfg.EffectiveReportTZ()), reportMode, nil)
	}
	return BuildReportForDay(cfg, cycle, reportDay, ifaceResults, generatedAt, reportMode, prevCycleSummary)
}

// BuildReportForDay computes all metrics, trends, forecasts, and alerts for a traffic report
// with an explicit reportDay (resolved in REPORT_TIMEZONE).
func BuildReportForDay(
	cfg config.Config,
	cycle billing.BillingCycle,
	reportDay billing.Date,
	ifaceResults []vnstat.InterfaceTraffic,
	generatedAt time.Time,
	reportMode string,
	prevCycleSummary *PrevCycleSummary,
) (TrafficReport, error) {
	divisor := cfg.UnitDivisor()
	mode := cfg.BillingMode

	var totalTB vnstat.TrafficBytes
	interfaceSummaries := make([]InterfaceSummary, 0, len(ifaceResults))
	for _, item := range ifaceResults {
		totalTB = totalTB.Add(item.CycleTotal)
		itemBillBytes, err := BillableBytes(item.CycleTotal, mode)
		if err != nil {
			return TrafficReport{}, err
		}
		interfaceSummaries = append(interfaceSummaries, InterfaceSummary{
			Interface: item.Interface,
			Rx:        BytesToUnit(item.CycleTotal.Rx, divisor),
			Tx:        BytesToUnit(item.CycleTotal.Tx, divisor),
			Billable:  BytesToUnit(itemBillBytes, divisor),
		})
	}

	cycleBillBytes, err := BillableBytes(totalTB, mode)
	if err != nil {
		return TrafficReport{}, err
	}
	cycleRx := BytesToUnit(totalTB.Rx, divisor)
	cycleTx := BytesToUnit(totalTB.Tx, divisor)
	cycleTotal := BytesToUnit(totalTB.Total(), divisor)
	cycleBillable := BytesToUnit(cycleBillBytes, divisor)

	// Merge daily records across interfaces
	mergedDaily := make(map[billing.Date]vnstat.TrafficBytes)
	for _, item := range ifaceResults {
		for d, tb := range item.DailyRecords {
			mergedDaily[d] = mergedDaily[d].Add(tb)
		}
	}

	// Merge timezone-exact single-day overrides when every interface has exact data for that day
	mergedExactSingle := make(map[billing.Date]vnstat.TrafficBytes)
	allHaveExactFor := func(targetDay billing.Date) bool {
		if len(ifaceResults) == 0 {
			return false
		}
		for _, item := range ifaceResults {
			if _, ok := item.ExactSingleDays[targetDay]; !ok {
				return false
			}
		}
		return true
	}

	if reportDay == (billing.Date{}) {
		reportDay = cycle.ReferenceDate
	}
	prevDay := reportDay.AddDays(-1)
	separateReportTZ := cfg.HasSeparateReportTimezone()

	maxOffset := cfg.TrendDays - 1
	if maxOffset < 1 {
		maxOffset = 1
	}
	for offset := 0; offset <= maxOffset; offset++ {
		candidate := reportDay.AddDays(-offset)
		if allHaveExactFor(candidate) {
			var sumTB vnstat.TrafficBytes
			for _, item := range ifaceResults {
				sumTB = sumTB.Add(item.ExactSingleDays[candidate])
			}
			mergedExactSingle[candidate] = sumTB
		}
	}

	lookupDay := func(d billing.Date) vnstat.TrafficBytes {
		if tb, ok := mergedExactSingle[d]; ok {
			return tb
		}
		return mergedDaily[d]
	}

	reportDayTB := lookupDay(reportDay)
	reportDayBillBytes, err := BillableBytes(reportDayTB, mode)
	if err != nil {
		return TrafficReport{}, err
	}
	reportDayRx := BytesToUnit(reportDayTB.Rx, divisor)
	reportDayTx := BytesToUnit(reportDayTB.Tx, divisor)
	reportDayBillable := BytesToUnit(reportDayBillBytes, divisor)

	var prevDayBillable *float64
	var dayOverDayPct *float64
	if (separateReportTZ && reportMode != "prev_cycle") || !prevDay.Before(cycle.StartDate) {
		prevDayTB := lookupDay(prevDay)
		prevBillBytes, err := BillableBytes(prevDayTB, mode)
		if err != nil {
			return TrafficReport{}, err
		}
		pb := BytesToUnit(prevBillBytes, divisor)
		prevDayBillable = floatPtr(pb)
		if pb > 0 {
			dod := ((reportDayBillable - pb) / pb) * 100.0
			dayOverDayPct = floatPtr(dod)
		}
	}

	dailyAvg := cycleBillable / float64(cycle.ElapsedDays())
	projectedTotal := dailyAvg * float64(cycle.TotalDays())

	var usagePct *float64
	var remainingQuota *float64
	var dailyBudgetRemaining *float64
	var projectedPct *float64

	if cfg.MonthlyLimit > 0 {
		up := (cycleBillable / cfg.MonthlyLimit) * 100.0
		usagePct = floatPtr(up)

		rem := math.Max(0.0, cfg.MonthlyLimit-cycleBillable)
		remainingQuota = floatPtr(rem)

		if cycle.RemainingDays() > 0 {
			dailyBudgetRemaining = floatPtr(rem / float64(cycle.RemainingDays()))
		} else {
			dailyBudgetRemaining = floatPtr(rem)
		}

		pp := (projectedTotal / cfg.MonthlyLimit) * 100.0
		projectedPct = floatPtr(pp)
	}

	var alerts []AlertItem
	if usagePct != nil && len(cfg.AlertThresholds) > 0 {
		hasBreach := false
		highest := 0.0
		for _, t := range cfg.AlertThresholds {
			if *usagePct >= t {
				if !hasBreach || t > highest {
					highest = t
				}
				hasBreach = true
			}
		}
		if hasBreach {
			level := "warning"
			if *usagePct >= 95.0 || highest >= 100.0 {
				level = "critical"
			}
			alerts = append(alerts, AlertItem{
				Level:     level,
				Code:      "quota_threshold",
				MessageZh: fmt.Sprintf("周期流量已达配额 %.1f%%（超过 %g%% 告警阈值）", *usagePct, highest),
				MessageEn: fmt.Sprintf("Cycle usage reached %.1f%% of quota (exceeded %g%% threshold)", *usagePct, highest),
			})
		}
	}

	if cfg.DailySurgeMultiplier > 0 &&
		cycle.ElapsedDays() >= 3 &&
		dailyAvg > 0 &&
		reportDayBillable >= cfg.DailySurgeMin &&
		reportDayBillable >= dailyAvg*cfg.DailySurgeMultiplier {
		ratio := reportDayBillable / dailyAvg
		alerts = append(alerts, AlertItem{
			Level: "warning",
			Code:  "daily_surge",
			MessageZh: fmt.Sprintf(
				"%s 单日流量 %.2f %s 异常偏高，为周期日均的 %.1f 倍",
				reportDay, reportDayBillable, cfg.TrafficUnit, ratio,
			),
			MessageEn: fmt.Sprintf(
				"Traffic spike on %s: %.2f %s (%.1fx cycle daily average)",
				reportDay, reportDayBillable, cfg.TrafficUnit, ratio,
			),
		})
	}

	statusLevel := "ok"
	for _, a := range alerts {
		if a.Level == "critical" {
			statusLevel = "critical"
			break
		}
		if a.Level == "warning" {
			statusLevel = "warning"
		}
	}

	var recentDays []DailySummary
	if cfg.TrendDays > 0 {
		for offset := 0; offset < cfg.TrendDays; offset++ {
			d := reportDay.AddDays(-offset)
			if (!separateReportTZ || reportMode == "prev_cycle") && d.Before(cycle.StartDate) {
				break
			}
			tb := lookupDay(d)
			dayBillBytes, err := BillableBytes(tb, mode)
			if err != nil {
				return TrafficReport{}, err
			}
			recentDays = append(recentDays, DailySummary{
				Day:      d,
				Rx:       BytesToUnit(tb.Rx, divisor),
				Tx:       BytesToUnit(tb.Tx, divisor),
				Billable: BytesToUnit(dayBillBytes, divisor),
			})
		}
	}

	interfacesCopy := make([]string, len(cfg.Interfaces))
	copy(interfacesCopy, cfg.Interfaces)

	return TrafficReport{
		ServerName:           cfg.ServerName,
		Interfaces:           interfacesCopy,
		Cycle:                cycle,
		ResetTimezoneName:    cfg.ResetTimezoneName,
		ReportTimezoneName:   cfg.EffectiveReportTimezoneName(),
		ReportDay:            reportDay,
		GeneratedAt:          generatedAt,
		ReportMode:           reportMode,
		BillingMode:          mode,
		TrafficUnit:          cfg.TrafficUnit,
		UnitDivisor:          divisor,
		CycleRx:              cycleRx,
		CycleTx:              cycleTx,
		CycleTotal:           cycleTotal,
		CycleBillable:        cycleBillable,
		ReportDayRx:          reportDayRx,
		ReportDayTx:          reportDayTx,
		ReportDayBillable:    reportDayBillable,
		PrevDayBillable:      prevDayBillable,
		DayOverDayPct:        dayOverDayPct,
		DailyAvg:             dailyAvg,
		MonthlyLimit:         cfg.MonthlyLimit,
		UsagePct:             usagePct,
		RemainingQuota:       remainingQuota,
		DailyBudgetRemaining: dailyBudgetRemaining,
		ProjectedTotal:       projectedTotal,
		ProjectedPct:         projectedPct,
		Alerts:               alerts,
		StatusLevel:          statusLevel,
		RecentDays:           recentDays,
		InterfaceSummaries:   interfaceSummaries,
		TimezonePrecision:    combinePrecision(ifaceResults),
		PrevCycleSummary:     prevCycleSummary,
	}, nil
}
