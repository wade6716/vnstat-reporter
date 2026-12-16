// Package scheduler provides a built-in timezone-aware daemon scheduler for container and standalone use.
package scheduler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/wade6716/vnstat-reporter/internal/billing"
	"github.com/wade6716/vnstat-reporter/internal/config"
)

// ComputeNextRun computes the earliest future scheduled time strictly after nowInTZ.
func ComputeNextRun(
	nowInTZ time.Time,
	scheduleTimes []config.ScheduleTime,
	loc *time.Location,
) (time.Time, error) {
	if len(scheduleTimes) == 0 {
		return time.Time{}, errors.New("schedule_times must not be empty")
	}

	baseDate := billing.DateFromTime(nowInTZ)
	var earliest time.Time
	found := false

	for _, dayOffset := range []int{0, 1, 2} {
		targetDay := baseDate.AddDays(dayOffset)
		for _, st := range scheduleTimes {
			dt := time.Date(targetDay.Year, targetDay.Month, targetDay.Day, st.Hour, st.Minute, 0, 0, loc)
			if dt.After(nowInTZ) {
				if !found || dt.Before(earliest) {
					earliest = dt
					found = true
				}
			}
		}
	}

	if !found {
		return time.Time{}, errors.New("unable to compute next scheduled run time")
	}
	return earliest, nil
}

func formatDuration(d time.Duration) string {
	totalSec := int(math.Round(d.Seconds()))
	if totalSec < 0 {
		totalSec = 0
	}
	hours := totalSec / 3600
	rem := totalSec % 3600
	minutes := rem / 60
	secs := rem % 60
	if hours > 0 {
		return fmt.Sprintf("%dh %dm %ds", hours, minutes, secs)
	}
	if minutes > 0 {
		return fmt.Sprintf("%dm %ds", minutes, secs)
	}
	return fmt.Sprintf("%ds", secs)
}

// DaemonOptions configures the built-in daemon scheduler for daily reports and optional anomaly monitoring.
type DaemonOptions struct {
	RunReport       func() int
	Location        *time.Location
	TimezoneName    string
	ScheduleTimes   []config.ScheduleTime
	RunOnStart      bool
	AnomalyCheck    func() int
	AnomalyInterval time.Duration
	AnomalySummary  string
	BackgroundPoll  func(context.Context)
}

// RunDaemon executes runOnce daily at scheduleTimes in loc until ctx is cancelled.
func RunDaemon(
	ctx context.Context,
	runOnce func() int,
	loc *time.Location,
	tzName string,
	scheduleTimes []config.ScheduleTime,
	runOnStart bool,
) int {
	return RunDaemonWithOptions(ctx, DaemonOptions{
		RunReport:     runOnce,
		Location:      loc,
		TimezoneName:  tzName,
		ScheduleTimes: scheduleTimes,
		RunOnStart:    runOnStart,
	})
}

// RunDaemonWithOptions runs daily scheduled reports and optional high-frequency anomaly checks
// in a single coordinated event loop until ctx is cancelled.
func RunDaemonWithOptions(ctx context.Context, opts DaemonOptions) int {
	var wg sync.WaitGroup
	bgCtx, bgCancel := context.WithCancel(ctx)
	defer func() {
		bgCancel()
		wg.Wait()
	}()

	if opts.BackgroundPoll != nil && ctx.Err() == nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			opts.BackgroundPoll(bgCtx)
		}()
	}

	parts := make([]string, len(opts.ScheduleTimes))
	for i, st := range opts.ScheduleTimes {
		parts[i] = st.String()
	}
	slog.Info(fmt.Sprintf(
		"Scheduler started (timezone=%s, schedule=%s, run_on_start=%t).",
		opts.TimezoneName, strings.Join(parts, ", "), opts.RunOnStart,
	))

	if opts.RunOnStart && opts.RunReport != nil && ctx.Err() == nil {
		slog.Info("RUN_ON_START is enabled; executing initial report now...")
		if rc := opts.RunReport(); rc != 0 {
			slog.Warn(fmt.Sprintf("Initial report exited with code %d; scheduler will continue.", rc))
		}
	}

	var anomalyTicker *time.Ticker
	var anomalyCh <-chan time.Time
	if opts.AnomalyCheck != nil && opts.AnomalyInterval > 0 {
		summary := opts.AnomalySummary
		if summary == "" {
			summary = fmt.Sprintf("interval=%s", opts.AnomalyInterval)
		}
		slog.Info(fmt.Sprintf("Anomaly monitor started (%s).", summary))
		if ctx.Err() == nil {
			if rc := opts.AnomalyCheck(); rc != 0 {
				slog.Warn(fmt.Sprintf("Initial anomaly check exited with code %d; monitor will continue.", rc))
			}
		}
		anomalyTicker = time.NewTicker(opts.AnomalyInterval)
		defer anomalyTicker.Stop()
		anomalyCh = anomalyTicker.C
	}

	for ctx.Err() == nil {
		nowInTZ := time.Now().UTC().In(opts.Location)
		nextRun, err := ComputeNextRun(nowInTZ, opts.ScheduleTimes, opts.Location)
		if err != nil {
			slog.Error(fmt.Sprintf("Scheduler error: %v", err))
			return 1
		}
		waitDur := nextRun.Sub(nowInTZ)
		if waitDur < 0 {
			waitDur = 0
		}
		slog.Info(fmt.Sprintf(
			"Next report scheduled at %s (in %s).",
			nextRun.Format("2006-01-02 15:04:05 MST"),
			formatDuration(waitDur),
		))

		reportTimer := time.NewTimer(waitDur)
		triggeredReport := false
		for !triggeredReport {
			select {
			case <-ctx.Done():
				reportTimer.Stop()
				slog.Info("Scheduler stopped.")
				return 0
			case <-anomalyCh:
				if ctx.Err() != nil {
					reportTimer.Stop()
					slog.Info("Scheduler stopped.")
					return 0
				}
				if rc := opts.AnomalyCheck(); rc != 0 {
					slog.Warn(fmt.Sprintf("Periodic anomaly check exited with code %d; monitor will continue.", rc))
				}
			case <-reportTimer.C:
				triggeredReport = true
			}
		}

		if ctx.Err() != nil {
			break
		}
		slog.Info("Triggering scheduled report...")
		if opts.RunReport != nil {
			if rc := opts.RunReport(); rc != 0 {
				slog.Error(fmt.Sprintf("Scheduled report failed with exit code %d; waiting for next cycle.", rc))
			}
		}
	}

	slog.Info("Scheduler stopped.")
	return 0
}
