// Package anomaly implements high-frequency rolling-baseline traffic anomaly detection
// and stateful cooldown, escalation, and recovery tracking.
package anomaly

import (
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/wade6716/vnstat-reporter/internal/analytics"
	"github.com/wade6716/vnstat-reporter/internal/config"
	"github.com/wade6716/vnstat-reporter/internal/vnstat"
)

const (
	// RecoveryHysteresisRatio requires traffic to drop below 80% of the alert threshold
	// before an active anomaly incident is considered resolved.
	RecoveryHysteresisRatio = 0.8

	// DefaultRecentWindowCount is the number of recent windows included in alert trend tables.
	DefaultRecentWindowCount = 8
)

// WindowSample summarizes traffic for a single time window.
type WindowSample struct {
	StartUTC   time.Time
	EndUTC     time.Time
	Elapsed    time.Duration // Actual elapsed duration (equals EndUTC-StartUTC unless in-progress)
	RxBytes    int64
	TxBytes    int64
	BillBytes  int64
	Rx         float64
	Tx         float64
	Total      float64
	Billable   float64
	Ratio      *float64 // Billable / BaselineMedian (nil when baseline median is 0)
	InProgress bool
	Anomalous  bool
}

// AvgBitsPerSec returns the average billable bitrate in bits per second over the window.
func (w WindowSample) AvgBitsPerSec() float64 {
	sec := w.Elapsed.Seconds()
	if sec <= 0 {
		sec = w.EndUTC.Sub(w.StartUTC).Seconds()
	}
	if sec <= 0 {
		return 0
	}
	return (float64(w.BillBytes) * 8.0) / sec
}

// AvgBytesPerSec returns the average billable byte rate in bytes per second over the window.
func (w WindowSample) AvgBytesPerSec() float64 {
	sec := w.Elapsed.Seconds()
	if sec <= 0 {
		sec = w.EndUTC.Sub(w.StartUTC).Seconds()
	}
	if sec <= 0 {
		return 0
	}
	return float64(w.BillBytes) / sec
}

// InterfaceWindowUsage holds one interface's traffic contribution inside the evaluated window.
type InterfaceWindowUsage struct {
	Interface string
	Rx        float64
	Tx        float64
	Billable  float64
	SharePct  float64
}

// CycleContext carries optional current billing cycle quota context to enrich alert emails.
type CycleContext struct {
	CycleStart    string
	CycleEnd      string
	CycleBillable float64
	MonthlyLimit  float64
	UsagePct      *float64
}

// Evaluation holds the full result of a single anomaly detection pass.
type Evaluation struct {
	ServerName         string
	Interfaces         []string
	ResetTimezoneName  string
	ResetTZ            *time.Location
	ReportTimezoneName string
	ReportTZ           *time.Location
	EvaluatedAt        time.Time
	BillingMode        string
	TrafficUnit        string
	UnitDivisor        int64

	Granularity      string // "5m" or "1h"
	FallbackToHourly bool
	Window           time.Duration
	BaselineHours    int

	CurrentWindow WindowSample

	BaselineSamples   int
	BaselineMedian    float64
	BaselineMean      float64
	BaselineP90       float64
	BaselineThreshold *float64 // max(median * multiplier, minTraffic) when baseline rule is active
	AbsLimit          float64  // > 0 when hard cap is enabled
	EffectiveLimit    float64  // Lowest active threshold (used for display and recovery hysteresis)
	Multiplier        float64
	MinTraffic        float64
	MinSamples        int

	Triggered              bool
	BaselineTriggered      bool
	AbsLimitTriggered      bool
	BelowRecoveryThreshold bool
	Level                  string // "ok", "warning", "critical"
	Reasons                []string
	SkippedReason          string // "", "no_data", "stale_data", "insufficient_samples"

	InterfaceUsages []InterfaceWindowUsage
	RecentWindows   []WindowSample
	CycleContext    *CycleContext
}

// DisplayTZ returns ReportTZ if set, falling back to ResetTZ or time.UTC.
func (e Evaluation) DisplayTZ() *time.Location {
	if e.ReportTZ != nil {
		return e.ReportTZ
	}
	if e.ResetTZ != nil {
		return e.ResetTZ
	}
	return time.UTC
}

// DisplayTimezoneName returns ReportTimezoneName if set, otherwise ResetTimezoneName.
func (e Evaluation) DisplayTimezoneName() string {
	if e.ReportTimezoneName != "" {
		return e.ReportTimezoneName
	}
	return e.ResetTimezoneName
}

type bucketSeries struct {
	step          time.Duration
	granularity   string
	merged        map[int64]vnstat.TrafficBytes
	perInterface  map[string]map[int64]vnstat.TrafficBytes
	earliestUTC   time.Time
	latestUTC     time.Time
	hasData       bool
	latestCompUTC time.Time
	hasCompleted  bool
	hasInProgress bool
}

func buildBucketSeries(series []vnstat.InterfaceSeries, useFiveMin bool, nowUTC time.Time) bucketSeries {
	step := time.Hour
	gran := "1h"
	if useFiveMin {
		step = 5 * time.Minute
		gran = "5m"
	}

	bs := bucketSeries{
		step:         step,
		granularity:  gran,
		merged:       make(map[int64]vnstat.TrafficBytes),
		perInterface: make(map[string]map[int64]vnstat.TrafficBytes, len(series)),
	}

	for _, s := range series {
		perMap := make(map[int64]vnstat.TrafficBytes)
		var buckets []vnstat.TimeBucket
		if useFiveMin {
			buckets = s.FiveMinute
		} else {
			buckets = s.Hourly
		}
		for _, b := range buckets {
			// Ignore future buckets that lie beyond current time (clock skew safeguard)
			if b.StartUTC.After(nowUTC) {
				continue
			}
			key := b.StartUTC.Unix()
			bs.merged[key] = bs.merged[key].Add(b.Traffic)
			perMap[key] = perMap[key].Add(b.Traffic)

			if !bs.hasData {
				bs.earliestUTC = b.StartUTC
				bs.latestUTC = b.StartUTC
				bs.hasData = true
			} else {
				if b.StartUTC.Before(bs.earliestUTC) {
					bs.earliestUTC = b.StartUTC
				}
				if b.StartUTC.After(bs.latestUTC) {
					bs.latestUTC = b.StartUTC
				}
			}

			if !b.StartUTC.Add(step).After(nowUTC) {
				if !bs.hasCompleted || b.StartUTC.After(bs.latestCompUTC) {
					bs.latestCompUTC = b.StartUTC
					bs.hasCompleted = true
				}
			}
		}
		bs.perInterface[s.Interface] = perMap
	}

	if bs.hasData && bs.latestUTC.Add(step).After(nowUTC) {
		bs.hasInProgress = true
	}

	return bs
}

func (bs bucketSeries) span() time.Duration {
	if !bs.hasData {
		return 0
	}
	return bs.latestUTC.Sub(bs.earliestUTC) + bs.step
}

func (bs bucketSeries) sumMerged(winStart, winEnd time.Time) vnstat.TrafficBytes {
	var total vnstat.TrafficBytes
	for t := winStart; t.Before(winEnd); t = t.Add(bs.step) {
		if tb, ok := bs.merged[t.Unix()]; ok {
			total = total.Add(tb)
		}
	}
	return total
}

func (bs bucketSeries) sumInterface(iface string, winStart, winEnd time.Time) vnstat.TrafficBytes {
	perMap := bs.perInterface[iface]
	var total vnstat.TrafficBytes
	for t := winStart; t.Before(winEnd); t = t.Add(bs.step) {
		if tb, ok := perMap[t.Unix()]; ok {
			total = total.Add(tb)
		}
	}
	return total
}

func calcMedian(sorted []float64) float64 {
	n := len(sorted)
	if n == 0 {
		return 0
	}
	mid := n / 2
	if n%2 == 1 {
		return sorted[mid]
	}
	return (sorted[mid-1] + sorted[mid]) / 2.0
}

func calcMean(vals []float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	var sum float64
	for _, v := range vals {
		sum += v
	}
	return sum / float64(len(vals))
}

func calcPercentile(sorted []float64, p float64) float64 {
	n := len(sorted)
	if n == 0 {
		return 0
	}
	if n == 1 {
		return sorted[0]
	}
	idx := p * float64(n-1)
	lo := int(math.Floor(idx))
	hi := int(math.Ceil(idx))
	if lo == hi {
		return sorted[lo]
	}
	frac := idx - float64(lo)
	return sorted[lo]*(1-frac) + sorted[hi]*frac
}

func floatPtr(v float64) *float64 {
	return &v
}

type windowEvalResult struct {
	sample            WindowSample
	baselineSamples   int
	baselineMedian    float64
	baselineMean      float64
	baselineP90       float64
	baselineThreshold *float64
	effectiveLimit    float64
	baselineTriggered bool
	absTriggered      bool
	triggered         bool
	belowRecovery     bool
}

func evaluateCandidateWindow(
	bs bucketSeries,
	winStart time.Time,
	winEnd time.Time,
	inProgress bool,
	nowUTC time.Time,
	window time.Duration,
	cfg config.Config,
) (windowEvalResult, error) {
	divisor := cfg.UnitDivisor()
	curTB := bs.sumMerged(winStart, winEnd)
	curBillBytes, err := analytics.BillableBytes(curTB, cfg.BillingMode)
	if err != nil {
		return windowEvalResult{}, err
	}

	elapsed := winEnd.Sub(winStart)
	if inProgress {
		elapsed = nowUTC.Sub(winStart)
		if elapsed < time.Second {
			elapsed = time.Second
		}
		if elapsed > window {
			elapsed = window
		}
	}

	curBillable := analytics.BytesToUnit(curBillBytes, divisor)
	sample := WindowSample{
		StartUTC:   winStart,
		EndUTC:     winEnd,
		Elapsed:    elapsed,
		RxBytes:    curTB.Rx,
		TxBytes:    curTB.Tx,
		BillBytes:  curBillBytes,
		Rx:         analytics.BytesToUnit(curTB.Rx, divisor),
		Tx:         analytics.BytesToUnit(curTB.Tx, divisor),
		Total:      analytics.BytesToUnit(curTB.Total(), divisor),
		Billable:   curBillable,
		InProgress: inProgress,
	}

	// Build non-overlapping historical windows strictly before winStart within BaselineHours.
	maxLookbackStart := winStart.Add(-time.Duration(cfg.Anomaly.BaselineHours) * time.Hour)
	var histValues []float64
	for s := winStart.Add(-window); !s.Before(maxLookbackStart); s = s.Add(-window) {
		if s.Before(bs.earliestUTC) {
			break
		}
		tb := bs.sumMerged(s, s.Add(window))
		bBytes, err := analytics.BillableBytes(tb, cfg.BillingMode)
		if err != nil {
			return windowEvalResult{}, err
		}
		histValues = append(histValues, analytics.BytesToUnit(bBytes, divisor))
	}

	sortedHist := make([]float64, len(histValues))
	copy(sortedHist, histValues)
	sort.Float64s(sortedHist)

	median := calcMedian(sortedHist)
	mean := calcMean(sortedHist)
	p90 := calcPercentile(sortedHist, 0.90)

	if median > 0 {
		sample.Ratio = floatPtr(curBillable / median)
	}

	var baselineThreshold *float64
	baselineRuleActive := cfg.Anomaly.Multiplier > 0 && len(sortedHist) >= cfg.Anomaly.MinSamples
	baselineTriggered := false
	if baselineRuleActive {
		bt := math.Max(median*cfg.Anomaly.Multiplier, cfg.Anomaly.MinTraffic)
		baselineThreshold = floatPtr(bt)
		if curBillable >= bt && curBillable >= cfg.Anomaly.MinTraffic {
			baselineTriggered = true
		}
	}

	absRuleActive := cfg.Anomaly.AbsLimit > 0
	absTriggered := absRuleActive && curBillable >= cfg.Anomaly.AbsLimit

	effectiveLimit := 0.0
	if baselineThreshold != nil && absRuleActive {
		effectiveLimit = math.Min(*baselineThreshold, cfg.Anomaly.AbsLimit)
	} else if baselineThreshold != nil {
		effectiveLimit = *baselineThreshold
	} else if absRuleActive {
		effectiveLimit = cfg.Anomaly.AbsLimit
	}

	triggered := baselineTriggered || absTriggered
	sample.Anomalous = triggered

	belowRecovery := !triggered
	if effectiveLimit > 0 {
		belowRecovery = curBillable < effectiveLimit*RecoveryHysteresisRatio
	}

	return windowEvalResult{
		sample:            sample,
		baselineSamples:   len(sortedHist),
		baselineMedian:    median,
		baselineMean:      mean,
		baselineP90:       p90,
		baselineThreshold: baselineThreshold,
		effectiveLimit:    effectiveLimit,
		baselineTriggered: baselineTriggered,
		absTriggered:      absTriggered,
		triggered:         triggered,
		belowRecovery:     belowRecovery,
	}, nil
}

// Evaluate analyzes time-series traffic buckets against rolling historical median baselines
// and optional absolute traffic caps.
func Evaluate(
	cfg config.Config,
	series []vnstat.InterfaceSeries,
	cycleCtx *CycleContext,
	nowUTC time.Time,
) (Evaluation, error) {
	if nowUTC.IsZero() {
		nowUTC = time.Now().UTC()
	} else {
		nowUTC = nowUTC.UTC()
	}

	resetTZ := cfg.ResetTZ
	if resetTZ == nil {
		resetTZ = time.UTC
	}
	reportTZ := cfg.EffectiveReportTZ()

	interfacesCopy := make([]string, len(cfg.Interfaces))
	copy(interfacesCopy, cfg.Interfaces)

	eval := Evaluation{
		ServerName:         cfg.ServerName,
		Interfaces:         interfacesCopy,
		ResetTimezoneName:  cfg.ResetTimezoneName,
		ResetTZ:            resetTZ,
		ReportTimezoneName: cfg.EffectiveReportTimezoneName(),
		ReportTZ:           reportTZ,
		EvaluatedAt:        nowUTC.In(reportTZ),
		BillingMode:        cfg.BillingMode,
		TrafficUnit:        cfg.TrafficUnit,
		UnitDivisor:        cfg.UnitDivisor(),
		Window:            cfg.Anomaly.Window,
		BaselineHours:     cfg.Anomaly.BaselineHours,
		AbsLimit:          cfg.Anomaly.AbsLimit,
		Multiplier:        cfg.Anomaly.Multiplier,
		MinTraffic:        cfg.Anomaly.MinTraffic,
		MinSamples:        cfg.Anomaly.MinSamples,
		Level:             "ok",
		CycleContext:      cycleCtx,
	}

	fiveMinSeries := buildBucketSeries(series, true, nowUTC)
	hourlySeries := buildBucketSeries(series, false, nowUTC)

	baselineSpan := time.Duration(cfg.Anomaly.BaselineHours) * time.Hour

	var chosen bucketSeries
	effectiveWindow := cfg.Anomaly.Window

	if cfg.Anomaly.Window < time.Hour {
		if fiveMinSeries.hasData {
			chosen = fiveMinSeries
		} else if hourlySeries.hasData {
			chosen = hourlySeries
			effectiveWindow = time.Hour
			eval.FallbackToHourly = true
		}
	} else {
		// Window >= 1h: prefer 5-minute buckets for rolling precision if they cover the
		// requested baseline span (or hourly has no deeper coverage); otherwise use hourly.
		if fiveMinSeries.hasData && (!hourlySeries.hasData || fiveMinSeries.span() >= baselineSpan || fiveMinSeries.span() >= hourlySeries.span()) {
			chosen = fiveMinSeries
		} else if hourlySeries.hasData {
			chosen = hourlySeries
		}
	}

	eval.Window = effectiveWindow
	eval.Granularity = chosen.granularity

	if !chosen.hasData {
		eval.SkippedReason = "no_data"
		return eval, nil
	}

	// Stale data guard: prevent alerting or falsely recovering if vnstatd stopped updating.
	minStaleFloor := 30 * time.Minute
	if chosen.step >= time.Hour {
		minStaleFloor = 2 * time.Hour
	}
	maxStale := 2 * effectiveWindow
	if maxStale < minStaleFloor {
		maxStale = minStaleFloor
	}
	latestEnd := chosen.latestUTC.Add(chosen.step)
	if nowUTC.Sub(latestEnd) > maxStale {
		eval.SkippedReason = "stale_data"
		return eval, nil
	}

	var completedRes, inProgRes windowEvalResult
	var hasCompletedEval, hasInProgEval bool

	if chosen.hasCompleted {
		compEnd := chosen.latestCompUTC.Add(chosen.step)
		compStart := compEnd.Add(-effectiveWindow)
		res, err := evaluateCandidateWindow(chosen, compStart, compEnd, false, nowUTC, effectiveWindow, cfg)
		if err != nil {
			return Evaluation{}, err
		}
		completedRes = res
		hasCompletedEval = true
	}

	if chosen.hasInProgress {
		progEnd := chosen.latestUTC.Add(chosen.step)
		progStart := progEnd.Add(-effectiveWindow)
		res, err := evaluateCandidateWindow(chosen, progStart, progEnd, true, nowUTC, effectiveWindow, cfg)
		if err != nil {
			return Evaluation{}, err
		}
		inProgRes = res
		hasInProgEval = true
	}

	// Pick which window represents the current check:
	// - If an in-progress window already exceeds the threshold, report it immediately (zero wait).
	// - Otherwise prefer the latest completed window so normal checks and recoveries use full windows.
	var selected windowEvalResult
	switch {
	case hasInProgEval && inProgRes.triggered:
		selected = inProgRes
	case hasCompletedEval:
		selected = completedRes
	case hasInProgEval:
		selected = inProgRes
	default:
		eval.SkippedReason = "no_data"
		return eval, nil
	}

	eval.CurrentWindow = selected.sample
	eval.BaselineSamples = selected.baselineSamples
	eval.BaselineMedian = selected.baselineMedian
	eval.BaselineMean = selected.baselineMean
	eval.BaselineP90 = selected.baselineP90
	eval.BaselineThreshold = selected.baselineThreshold
	eval.EffectiveLimit = selected.effectiveLimit
	eval.BaselineTriggered = selected.baselineTriggered
	eval.AbsLimitTriggered = selected.absTriggered
	eval.Triggered = selected.triggered

	// Recovery requires every active candidate window (both completed and in-progress)
	// to be cleanly below the hysteresis threshold so a brand-new partial bucket cannot
	// trigger a premature recovery notification.
	belowRecovery := selected.belowRecovery
	if hasCompletedEval && !completedRes.belowRecovery {
		belowRecovery = false
	}
	if hasInProgEval && !inProgRes.belowRecovery {
		belowRecovery = false
	}
	eval.BelowRecoveryThreshold = belowRecovery

	if !eval.Triggered && cfg.Anomaly.Multiplier > 0 && eval.BaselineSamples < cfg.Anomaly.MinSamples && cfg.Anomaly.AbsLimit == 0 {
		eval.SkippedReason = "insufficient_samples"
	}

	if eval.BaselineTriggered {
		eval.Reasons = append(eval.Reasons, "baseline_surge")
	}
	if eval.AbsLimitTriggered {
		eval.Reasons = append(eval.Reasons, "abs_limit")
	}

	if eval.Triggered {
		eval.Level = "warning"
		if eval.AbsLimitTriggered {
			eval.Level = "critical"
		} else if eval.CurrentWindow.Ratio != nil && cfg.Anomaly.Multiplier > 0 && *eval.CurrentWindow.Ratio >= cfg.Anomaly.Multiplier*2.0 {
			eval.Level = "critical"
		}
	}

	// Per-interface breakdown for the selected window
	divisor := cfg.UnitDivisor()
	usages := make([]InterfaceWindowUsage, 0, len(series))
	var sumIfaceBillable float64
	for _, s := range series {
		tb := chosen.sumInterface(s.Interface, selected.sample.StartUTC, selected.sample.EndUTC)
		bBytes, err := analytics.BillableBytes(tb, cfg.BillingMode)
		if err != nil {
			return Evaluation{}, err
		}
		billable := analytics.BytesToUnit(bBytes, divisor)
		sumIfaceBillable += billable
		usages = append(usages, InterfaceWindowUsage{
			Interface: s.Interface,
			Rx:        analytics.BytesToUnit(tb.Rx, divisor),
			Tx:        analytics.BytesToUnit(tb.Tx, divisor),
			Billable:  billable,
		})
	}
	if sumIfaceBillable > 0 {
		for i := range usages {
			usages[i].SharePct = (usages[i].Billable / sumIfaceBillable) * 100.0
		}
	}
	eval.InterfaceUsages = usages

	// Recent non-overlapping windows (newest first) for trend context
	recent := make([]WindowSample, 0, DefaultRecentWindowCount)
	recent = append(recent, selected.sample)
	for i := 1; i < DefaultRecentWindowCount; i++ {
		wEnd := selected.sample.StartUTC.Add(-time.Duration(i-1) * effectiveWindow)
		wStart := wEnd.Add(-effectiveWindow)
		if wEnd.Before(chosen.earliestUTC) || wStart.Before(chosen.earliestUTC) {
			break
		}
		tb := chosen.sumMerged(wStart, wEnd)
		bBytes, err := analytics.BillableBytes(tb, cfg.BillingMode)
		if err != nil {
			return Evaluation{}, err
		}
		billable := analytics.BytesToUnit(bBytes, divisor)
		ws := WindowSample{
			StartUTC:  wStart,
			EndUTC:    wEnd,
			Elapsed:   effectiveWindow,
			RxBytes:   tb.Rx,
			TxBytes:   tb.Tx,
			BillBytes: bBytes,
			Rx:        analytics.BytesToUnit(tb.Rx, divisor),
			Tx:        analytics.BytesToUnit(tb.Tx, divisor),
			Total:     analytics.BytesToUnit(tb.Total(), divisor),
			Billable:  billable,
		}
		if eval.BaselineMedian > 0 {
			ws.Ratio = floatPtr(billable / eval.BaselineMedian)
		}
		if eval.EffectiveLimit > 0 && billable >= eval.EffectiveLimit {
			ws.Anomalous = true
		}
		recent = append(recent, ws)
	}
	eval.RecentWindows = recent

	return eval, nil
}

// FormatDurationCompact renders a duration concisely (e.g. "15m", "1h", "1h30m").
func FormatDurationCompact(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	totalMin := int(math.Round(d.Minutes()))
	if totalMin == 0 {
		sec := int(math.Round(d.Seconds()))
		return fmt.Sprintf("%ds", sec)
	}
	hours := totalMin / 60
	mins := totalMin % 60
	if hours > 0 && mins > 0 {
		return fmt.Sprintf("%dh%dm", hours, mins)
	}
	if hours > 0 {
		return fmt.Sprintf("%dh", hours)
	}
	return fmt.Sprintf("%dm", mins)
}
