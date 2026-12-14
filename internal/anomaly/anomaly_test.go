package anomaly

import (
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/wade6716/vnstat-reporter/internal/config"
	"github.com/wade6716/vnstat-reporter/internal/vnstat"
)

const (
	mib int64 = 1024 * 1024
	gib int64 = 1024 * 1024 * 1024
)

func baseAnomalyConfig() config.Config {
	return config.Config{
		ServerName:        "node-1",
		Interfaces:        []string{"eth0"},
		ResetTimezoneName: "UTC",
		ResetTZ:           time.UTC,
		VnstatTZ:          time.UTC,
		BillingMode:       "both",
		TrafficUnit:       "GiB",
		Anomaly: config.AnomalyConfig{
			Enabled:          true,
			CheckInterval:    5 * time.Minute,
			Window:           15 * time.Minute,
			BaselineHours:    24,
			Multiplier:       5.0,
			MinTraffic:       1.0,
			AbsLimit:         0,
			MinSamples:       6,
			ConsecutiveHits:  1,
			Cooldown:         60 * time.Minute,
			EscalationFactor: 2.0,
			NotifyRecovery:   true,
		},
	}
}

// makeFiveMinSeries creates count consecutive 5-minute buckets ending at endUTC.
func makeFiveMinSeries(iface string, endUTC time.Time, count int, rxPerBucket, txPerBucket int64) vnstat.InterfaceSeries {
	buckets := make([]vnstat.TimeBucket, 0, count)
	start := endUTC.Add(-time.Duration(count) * 5 * time.Minute)
	for i := 0; i < count; i++ {
		buckets = append(buckets, vnstat.TimeBucket{
			StartUTC: start.Add(time.Duration(i) * 5 * time.Minute),
			Duration: 5 * time.Minute,
			Traffic:  vnstat.TrafficBytes{Rx: rxPerBucket, Tx: txPerBucket},
		})
	}
	return vnstat.InterfaceSeries{Interface: iface, FiveMinute: buckets}
}

func TestEvaluateFiveMinuteNormalAndSurgeWithOutlierResistance(t *testing.T) {
	cfg := baseAnomalyConfig()
	now := time.Date(2026, time.December, 7, 14, 15, 0, 0, time.UTC)

	// 12 hours of steady traffic: 100 MiB RX + 100 MiB TX per 5m => 600 MiB (~0.586 GiB) per 15m
	s := makeFiveMinSeries("eth0", now, 12*12, 100*mib, 100*mib)

	// Inject 2 historical outlier spikes (5 GiB per 5m) to verify median is resistant to outliers
	s.FiveMinute[10].Traffic = vnstat.TrafficBytes{Rx: 5 * gib, Tx: 0}
	s.FiveMinute[30].Traffic = vnstat.TrafficBytes{Rx: 5 * gib, Tx: 0}

	// Normal check
	evalNormal, err := Evaluate(cfg, []vnstat.InterfaceSeries{s}, nil, now)
	if err != nil {
		t.Fatalf("Evaluate normal: %v", err)
	}
	if evalNormal.Triggered || evalNormal.Level != "ok" {
		t.Errorf("expected ok, got triggered=%v level=%s", evalNormal.Triggered, evalNormal.Level)
	}
	if evalNormal.Granularity != "5m" || evalNormal.Window != 15*time.Minute {
		t.Errorf("granularity=%s window=%s, want 5m/15m", evalNormal.Granularity, evalNormal.Window)
	}
	wantMedian := float64(600*mib) / float64(gib)
	if math.Abs(evalNormal.BaselineMedian-wantMedian) > 0.001 {
		t.Errorf("BaselineMedian = %.4f, want %.4f (outliers should not distort median)", evalNormal.BaselineMedian, wantMedian)
	}

	// Now inject a 4.5 GiB surge in the latest 15m (3 buckets of 1.5 GiB) -> ~7.7x median -> warning
	n := len(s.FiveMinute)
	s.FiveMinute[n-3].Traffic = vnstat.TrafficBytes{Rx: 1 * gib, Tx: 512 * mib}
	s.FiveMinute[n-2].Traffic = vnstat.TrafficBytes{Rx: 1 * gib, Tx: 512 * mib}
	s.FiveMinute[n-1].Traffic = vnstat.TrafficBytes{Rx: 1 * gib, Tx: 512 * mib}

	evalWarn, err := Evaluate(cfg, []vnstat.InterfaceSeries{s}, nil, now)
	if err != nil {
		t.Fatalf("Evaluate warn: %v", err)
	}
	if !evalWarn.Triggered || !evalWarn.BaselineTriggered || evalWarn.Level != "warning" {
		t.Errorf("expected warning baseline surge, got triggered=%v base=%v level=%s", evalWarn.Triggered, evalWarn.BaselineTriggered, evalWarn.Level)
	}
	if evalWarn.CurrentWindow.Ratio == nil || *evalWarn.CurrentWindow.Ratio < 7.0 {
		t.Errorf("expected ratio >= 7.0, got %v", evalWarn.CurrentWindow.Ratio)
	}
	if len(evalWarn.RecentWindows) != DefaultRecentWindowCount {
		t.Errorf("len(RecentWindows) = %d, want %d", len(evalWarn.RecentWindows), DefaultRecentWindowCount)
	}

	// Severe surge: 9 GiB in latest 15m -> ~15.4x median (>= 2 * 5.0 = 10x) -> critical
	s.FiveMinute[n-3].Traffic = vnstat.TrafficBytes{Rx: 3 * gib}
	s.FiveMinute[n-2].Traffic = vnstat.TrafficBytes{Rx: 3 * gib}
	s.FiveMinute[n-1].Traffic = vnstat.TrafficBytes{Rx: 3 * gib}

	evalCrit, err := Evaluate(cfg, []vnstat.InterfaceSeries{s}, nil, now)
	if err != nil {
		t.Fatalf("Evaluate crit: %v", err)
	}
	if !evalCrit.Triggered || evalCrit.Level != "critical" {
		t.Errorf("expected critical, got triggered=%v level=%s", evalCrit.Triggered, evalCrit.Level)
	}
}

func TestEvaluateFallbackToHourlyWhenFiveMinMissing(t *testing.T) {
	cfg := baseAnomalyConfig()
	now := time.Date(2026, time.December, 7, 15, 5, 0, 0, time.UTC)

	// Only hourly buckets (like vnStat v1)
	var hours []vnstat.TimeBucket
	for i := 0; i < 12; i++ {
		tb := vnstat.TrafficBytes{Rx: 500 * mib, Tx: 0}
		if i == 11 { // 14:00-15:00 completed hour spiked to 4 GiB (8x)
			tb = vnstat.TrafficBytes{Rx: 4 * gib, Tx: 0}
		}
		hours = append(hours, vnstat.TimeBucket{
			StartUTC: now.Truncate(time.Hour).Add(-time.Duration(12-i) * time.Hour),
			Duration: time.Hour,
			Traffic:  tb,
		})
	}

	eval, err := Evaluate(cfg, []vnstat.InterfaceSeries{{Interface: "eth0", Hourly: hours}}, nil, now)
	if err != nil {
		t.Fatalf("Evaluate hourly fallback: %v", err)
	}
	if !eval.FallbackToHourly || eval.Granularity != "1h" || eval.Window != time.Hour {
		t.Errorf("expected hourly fallback 1h, got fallback=%v gran=%s win=%s", eval.FallbackToHourly, eval.Granularity, eval.Window)
	}
	if !eval.Triggered || eval.Level != "warning" {
		t.Errorf("expected hourly surge warning, got triggered=%v level=%s", eval.Triggered, eval.Level)
	}
}

func TestEvaluateInProgressEarlyAlertAndNoPrematureRecovery(t *testing.T) {
	cfg := baseAnomalyConfig()
	// Check at 14:17 (so 14:00..14:15 is latest completed, 14:15..14:20 is in-progress with 2m elapsed)
	now := time.Date(2026, time.December, 7, 14, 17, 0, 0, time.UTC)

	// Steady 100 MiB/5m up to 14:15 (0.293 GiB per 15m), then huge spike in 14:15 partial bucket
	s := makeFiveMinSeries("eth0", time.Date(2026, time.December, 7, 14, 15, 0, 0, time.UTC), 12*6, 100*mib, 0)
	s.FiveMinute = append(s.FiveMinute, vnstat.TimeBucket{
		StartUTC: time.Date(2026, time.December, 7, 14, 15, 0, 0, time.UTC),
		Duration: 5 * time.Minute,
		Traffic:  vnstat.TrafficBytes{Rx: 3 * gib},
	})

	eval, err := Evaluate(cfg, []vnstat.InterfaceSeries{s}, nil, now)
	if err != nil {
		t.Fatalf("Evaluate in-progress spike: %v", err)
	}
	if !eval.Triggered || !eval.CurrentWindow.InProgress {
		t.Errorf("expected immediate in-progress trigger, got triggered=%v inProgress=%v", eval.Triggered, eval.CurrentWindow.InProgress)
	}

	// Reverse case: 14:00..14:15 completed window spiked, 14:15 partial bucket has tiny 10 MiB so far.
	// Must still stay triggered (based on completed window) and BelowRecoveryThreshold must be false!
	s2 := makeFiveMinSeries("eth0", time.Date(2026, time.December, 7, 14, 15, 0, 0, time.UTC), 12*6, 100*mib, 0)
	n := len(s2.FiveMinute)
	s2.FiveMinute[n-3].Traffic = vnstat.TrafficBytes{Rx: 1 * gib}
	s2.FiveMinute[n-2].Traffic = vnstat.TrafficBytes{Rx: 1 * gib}
	s2.FiveMinute[n-1].Traffic = vnstat.TrafficBytes{Rx: 1 * gib}
	s2.FiveMinute = append(s2.FiveMinute, vnstat.TimeBucket{
		StartUTC: time.Date(2026, time.December, 7, 14, 15, 0, 0, time.UTC),
		Duration: 5 * time.Minute,
		Traffic:  vnstat.TrafficBytes{Rx: 10 * mib},
	})

	eval2, err := Evaluate(cfg, []vnstat.InterfaceSeries{s2}, nil, now)
	if err != nil {
		t.Fatalf("Evaluate completed spike + tiny partial: %v", err)
	}
	if !eval2.Triggered || eval2.BelowRecoveryThreshold {
		t.Errorf("expected triggered=true & belowRecovery=false, got triggered=%v belowRecovery=%v", eval2.Triggered, eval2.BelowRecoveryThreshold)
	}
}

func TestEvaluateZeroMedianIdleServerAndColdStartAbsLimit(t *testing.T) {
	cfg := baseAnomalyConfig()
	now := time.Date(2026, time.December, 7, 14, 15, 0, 0, time.UTC)

	// Idle server: median = 0, sudden 1.5 GiB (> MinTraffic=1.0) should trigger without division by zero
	sIdle := makeFiveMinSeries("eth0", now, 12*6, 0, 0)
	sIdle.FiveMinute[len(sIdle.FiveMinute)-1].Traffic = vnstat.TrafficBytes{Rx: 1536 * mib}
	evalIdle, err := Evaluate(cfg, []vnstat.InterfaceSeries{sIdle}, nil, now)
	if err != nil {
		t.Fatalf("Evaluate idle: %v", err)
	}
	if !evalIdle.Triggered || evalIdle.CurrentWindow.Ratio != nil {
		t.Errorf("expected triggered with nil Ratio when median=0, got triggered=%v ratio=%v", evalIdle.Triggered, evalIdle.CurrentWindow.Ratio)
	}

	// Cold start (< MinSamples) skips baseline check, but AbsLimit still triggers critical!
	cfgAbs := baseAnomalyConfig()
	cfgAbs.Anomaly.AbsLimit = 5.0
	sShort := makeFiveMinSeries("eth0", now, 6, 10*mib, 0) // only 1 historical 15m window (< 6 MinSamples)
	sShort.FiveMinute[len(sShort.FiveMinute)-1].Traffic = vnstat.TrafficBytes{Rx: 6 * gib}

	evalAbs, err := Evaluate(cfgAbs, []vnstat.InterfaceSeries{sShort}, nil, now)
	if err != nil {
		t.Fatalf("Evaluate cold-start abs limit: %v", err)
	}
	if !evalAbs.Triggered || !evalAbs.AbsLimitTriggered || evalAbs.BaselineTriggered || evalAbs.Level != "critical" {
		t.Errorf("expected abs_limit critical only, got triggered=%v abs=%v base=%v level=%s",
			evalAbs.Triggered, evalAbs.AbsLimitTriggered, evalAbs.BaselineTriggered, evalAbs.Level)
	}
}

func TestEvaluateStaleDataGuard(t *testing.T) {
	cfg := baseAnomalyConfig()
	staleEnd := time.Date(2026, time.December, 7, 10, 0, 0, 0, time.UTC)
	now := time.Date(2026, time.December, 7, 14, 0, 0, 0, time.UTC)

	s := makeFiveMinSeries("eth0", staleEnd, 12*6, 100*mib, 0)
	s.FiveMinute[len(s.FiveMinute)-1].Traffic = vnstat.TrafficBytes{Rx: 10 * gib}

	eval, err := Evaluate(cfg, []vnstat.InterfaceSeries{s}, nil, now)
	if err != nil {
		t.Fatalf("Evaluate stale: %v", err)
	}
	if eval.SkippedReason != "stale_data" || eval.Triggered {
		t.Errorf("expected stale_data skip, got skipped=%q triggered=%v", eval.SkippedReason, eval.Triggered)
	}
}

func TestStateMachineHitsCooldownEscalationHysteresisRecovery(t *testing.T) {
	aCfg := config.AnomalyConfig{
		ConsecutiveHits:  2,
		Cooldown:         60 * time.Minute,
		EscalationFactor: 2.0,
		NotifyRecovery:   true,
	}

	t0 := time.Date(2026, time.December, 7, 14, 0, 0, 0, time.UTC)
	makeEval := func(triggered bool, belowRec bool, level string, billGiB float64) Evaluation {
		return Evaluation{
			ResetTZ:                time.UTC,
			UnitDivisor:            gib,
			TrafficUnit:            "GiB",
			Triggered:              triggered,
			BelowRecoveryThreshold: belowRec,
			Level:                  level,
			CurrentWindow: WindowSample{
				StartUTC:  t0,
				EndUTC:    t0.Add(15 * time.Minute),
				BillBytes: int64(billGiB * float64(gib)),
				Billable:  billGiB,
			},
		}
	}

	var st State
	var ev AlertEvent

	// 1st hit -> pending (ConsecutiveHits=2)
	st, ev = EvaluateTransition(st, makeEval(true, false, "warning", 3.0), aCfg, t0)
	if ev.Action != ActionNone || ev.Reason != "pending_hits" || st.Active {
		t.Fatalf("step 1: got action=%s reason=%s active=%v", ev.Action, ev.Reason, st.Active)
	}

	// 2nd hit -> confirmed new anomaly alert
	st, ev = EvaluateTransition(st, makeEval(true, false, "warning", 3.2), aCfg, t0.Add(5*time.Minute))
	if ev.Action != ActionAlert || ev.Reason != "new_anomaly" || !st.Active || st.AlertCount != 1 {
		t.Fatalf("step 2: got action=%s reason=%s active=%v count=%d", ev.Action, ev.Reason, st.Active, st.AlertCount)
	}

	// 10m later, still 3.5 GiB (< 2x of 3.2) -> suppressed by cooldown
	st, ev = EvaluateTransition(st, makeEval(true, false, "warning", 3.5), aCfg, t0.Add(15*time.Minute))
	if ev.Action != ActionSuppress || st.AlertCount != 1 {
		t.Fatalf("step 3: expected suppress, got action=%s count=%d", ev.Action, st.AlertCount)
	}

	// 20m later, traffic doubles to 6.5 GiB (>= 2x of 3.2) -> escalates immediately despite cooldown!
	st, ev = EvaluateTransition(st, makeEval(true, false, "warning", 6.5), aCfg, t0.Add(25*time.Minute))
	if ev.Action != ActionAlert || ev.Reason != "escalated" || st.AlertCount != 2 {
		t.Fatalf("step 4: expected escalation alert, got action=%s reason=%s count=%d", ev.Action, ev.Reason, st.AlertCount)
	}

	// 65m after last alert, still anomalous -> cooldown reminder
	st, ev = EvaluateTransition(st, makeEval(true, false, "warning", 5.0), aCfg, t0.Add(90*time.Minute))
	if ev.Action != ActionAlert || ev.Reason != "cooldown_reminder" || st.AlertCount != 3 {
		t.Fatalf("step 5: expected cooldown reminder, got action=%s reason=%s count=%d", ev.Action, ev.Reason, st.AlertCount)
	}

	// Traffic drops into hysteresis band (not triggered, but BelowRecoveryThreshold=false) -> hold Active
	st, ev = EvaluateTransition(st, makeEval(false, false, "ok", 2.7), aCfg, t0.Add(95*time.Minute))
	if ev.Action != ActionNone || ev.Reason != "hysteresis_hold" || !st.Active {
		t.Fatalf("step 6: expected hysteresis_hold, got action=%s reason=%s active=%v", ev.Action, ev.Reason, st.Active)
	}

	// Traffic cleanly below 80% threshold -> Recovery notification with peak=6.5 GiB & 3 alerts
	st, ev = EvaluateTransition(st, makeEval(false, true, "ok", 0.5), aCfg, t0.Add(105*time.Minute))
	if ev.Action != ActionRecovery || ev.Reason != "recovery" || st.Active {
		t.Fatalf("step 7: expected recovery, got action=%s reason=%s active=%v", ev.Action, ev.Reason, st.Active)
	}
	if math.Abs(ev.PeakTraffic-6.5) > 0.01 || ev.AlertCount != 3 || ev.IncidentDuration != 100*time.Minute {
		t.Errorf("recovery metadata mismatch: peak=%.2f count=%d dur=%s", ev.PeakTraffic, ev.AlertCount, ev.IncidentDuration)
	}
}

func TestStateStoreAtomicPersistenceAndCorruptHandling(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "state.json")

	store := NewStateStore(path)
	st, err := store.Load()
	if err != nil || st.Active {
		t.Fatalf("initial Load: st=%+v err=%v", st, err)
	}

	want := State{
		Active:         true,
		Level:          "critical",
		LastAlertAt:    time.Date(2026, time.December, 7, 14, 15, 0, 0, time.UTC),
		LastAlertBytes: 5 * gib,
		AlertCount:     2,
	}
	if err := store.Save(want); err != nil {
		t.Fatalf("Save: %v", err)
	}

	store2 := NewStateStore(path)
	got, err := store2.Load()
	if err != nil {
		t.Fatalf("reload Load: %v", err)
	}
	if !got.Active || got.Level != "critical" || got.LastAlertBytes != 5*gib || got.AlertCount != 2 {
		t.Errorf("reloaded state mismatch: got %+v, want %+v", got, want)
	}

	// Corrupt JSON returns error
	if err := os.WriteFile(path, []byte("{bad-json"), 0o600); err != nil {
		t.Fatalf("corrupt write: %v", err)
	}
	if _, err := store2.Load(); err == nil {
		t.Errorf("expected error for corrupt state file")
	}

	// Memory-only path resolution
	if gotPath := ResolveStatePath("memory", "vps-1"); gotPath != "" {
		t.Errorf("ResolveStatePath(memory) = %q, want empty", gotPath)
	}
}

func TestEvaluateAndTransitionUseReportTZForDisplay(t *testing.T) {
	toronto, err := time.LoadLocation("America/Toronto")
	if err != nil {
		t.Fatalf("load America/Toronto: %v", err)
	}
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("load Asia/Shanghai: %v", err)
	}

	cfg := baseAnomalyConfig()
	cfg.ResetTimezoneName = "America/Toronto"
	cfg.ResetTZ = toronto
	cfg.ReportTimezoneName = "Asia/Shanghai"
	cfg.ReportTZ = shanghai

	now := time.Date(2026, time.December, 23, 0, 0, 0, 0, time.UTC) // 08:00 CST, 19:00 EST (Dec 22)
	s := makeFiveMinSeries("eth0", now, 12*12, 100*mib, 100*mib)
	n := len(s.FiveMinute)
	s.FiveMinute[n-3].Traffic = vnstat.TrafficBytes{Rx: 2 * gib}
	s.FiveMinute[n-2].Traffic = vnstat.TrafficBytes{Rx: 2 * gib}
	s.FiveMinute[n-1].Traffic = vnstat.TrafficBytes{Rx: 2 * gib}

	eval, err := Evaluate(cfg, []vnstat.InterfaceSeries{s}, nil, now)
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	if !eval.Triggered {
		t.Fatalf("expected anomaly triggered")
	}
	if eval.DisplayTZ().String() != "Asia/Shanghai" || eval.DisplayTimezoneName() != "Asia/Shanghai" {
		t.Errorf("DisplayTZ=%s (%s), want Asia/Shanghai", eval.DisplayTZ(), eval.DisplayTimezoneName())
	}
	if eval.EvaluatedAt.Location().String() != "Asia/Shanghai" || eval.EvaluatedAt.Day() != 23 || eval.EvaluatedAt.Hour() != 8 {
		t.Errorf("EvaluatedAt = %s, want 2026-12-23 08:00 CST", eval.EvaluatedAt)
	}

	_, ev := EvaluateTransition(State{}, eval, cfg.Anomaly, now)
	if ev.Action != ActionAlert {
		t.Fatalf("expected ActionAlert, got %s", ev.Action)
	}
	if ev.IncidentStart.Location().String() != "Asia/Shanghai" || ev.PeakAt.Location().String() != "Asia/Shanghai" {
		t.Errorf("incident timestamps should use Asia/Shanghai, got start=%s peak=%s", ev.IncidentStart.Location(), ev.PeakAt.Location())
	}
}
