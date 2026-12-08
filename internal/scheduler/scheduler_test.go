package scheduler

import (
	"context"
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/wade6716/vnstat-reporter/internal/config"
)

func TestComputeNextRunSameDayAndNextDay(t *testing.T) {
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("load Asia/Shanghai: %v", err)
	}

	times := []config.ScheduleTime{{Hour: 0, Minute: 10}, {Hour: 12, Minute: 0}}

	nowBefore := time.Date(2026, time.December, 2, 0, 5, 0, 0, shanghai)
	nxt, err := ComputeNextRun(nowBefore, times, shanghai)
	if err != nil {
		t.Fatalf("ComputeNextRun before: %v", err)
	}
	want1 := time.Date(2026, time.December, 2, 0, 10, 0, 0, shanghai)
	if !nxt.Equal(want1) {
		t.Errorf("got %s, want %s", nxt, want1)
	}

	nowBetween := time.Date(2026, time.December, 2, 0, 10, 0, 0, shanghai)
	nxt2, err := ComputeNextRun(nowBetween, times, shanghai)
	if err != nil {
		t.Fatalf("ComputeNextRun between: %v", err)
	}
	want2 := time.Date(2026, time.December, 2, 12, 0, 0, 0, shanghai)
	if !nxt2.Equal(want2) {
		t.Errorf("got %s, want %s", nxt2, want2)
	}

	nowAfter := time.Date(2026, time.December, 2, 23, 59, 0, 0, shanghai)
	nxt3, err := ComputeNextRun(nowAfter, []config.ScheduleTime{{Hour: 0, Minute: 10}}, shanghai)
	if err != nil {
		t.Fatalf("ComputeNextRun after: %v", err)
	}
	want3 := time.Date(2026, time.December, 3, 0, 10, 0, 0, shanghai)
	if !nxt3.Equal(want3) {
		t.Errorf("got %s, want %s", nxt3, want3)
	}
}

func TestDaemonRunOnStartAndGracefulStop(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	calls := 0
	job := func() int {
		calls++
		cancel()
		return 0
	}

	rc := RunDaemon(ctx, job, time.UTC, "UTC", []config.ScheduleTime{{Hour: 23, Minute: 59}}, true)
	if rc != 0 {
		t.Errorf("RunDaemon rc = %d, want 0", rc)
	}
	if calls != 1 {
		t.Errorf("calls = %d, want 1", calls)
	}
}

func TestDaemonWithPeriodicAnomalyChecks(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	reportCalls := 0
	anomalyCalls := 0

	rc := RunDaemonWithOptions(ctx, DaemonOptions{
		RunReport: func() int {
			reportCalls++
			return 0
		},
		Location:      time.UTC,
		TimezoneName:  "UTC",
		ScheduleTimes: []config.ScheduleTime{{Hour: 23, Minute: 59}},
		RunOnStart:    false,
		AnomalyCheck: func() int {
			anomalyCalls++
			if anomalyCalls >= 3 {
				cancel()
			}
			return 0
		},
		AnomalyInterval: 15 * time.Millisecond,
		AnomalySummary:  "interval=15ms",
	})

	if rc != 0 {
		t.Errorf("RunDaemonWithOptions rc = %d, want 0", rc)
	}
	if reportCalls != 0 {
		t.Errorf("reportCalls = %d, want 0", reportCalls)
	}
	if anomalyCalls < 3 {
		t.Errorf("anomalyCalls = %d, want >= 3", anomalyCalls)
	}
}
