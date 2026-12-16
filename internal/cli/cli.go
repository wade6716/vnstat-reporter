// Package cli implements the command-line interface for vnStat Reporter.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/wade6716/vnstat-reporter/internal/analytics"
	"github.com/wade6716/vnstat-reporter/internal/anomaly"
	"github.com/wade6716/vnstat-reporter/internal/billing"
	"github.com/wade6716/vnstat-reporter/internal/config"
	"github.com/wade6716/vnstat-reporter/internal/formatter"
	"github.com/wade6716/vnstat-reporter/internal/notifier"
	"github.com/wade6716/vnstat-reporter/internal/scheduler"
	"github.com/wade6716/vnstat-reporter/internal/version"
	"github.com/wade6716/vnstat-reporter/internal/vnstat"
)

var validFormats = []string{"text", "html", "telegram"}

// fetchRawInterfacesFunc and nowUTCFunc are overridable in unit tests.
var (
	fetchRawInterfacesFunc = vnstat.FetchRawInterfaces
	nowUTCFunc             = func() time.Time { return time.Now().UTC() }
)

type channelFlag struct {
	values []string
	set    bool
}

func (c *channelFlag) String() string {
	return strings.Join(c.values, ",")
}

func (c *channelFlag) Set(raw string) error {
	c.set = true
	for _, item := range strings.Split(raw, ",") {
		ch := strings.ToLower(strings.TrimSpace(item))
		if ch != "" && !slices.Contains(c.values, ch) {
			c.values = append(c.values, ch)
		}
	}
	return nil
}

func configureLogging(verbose bool, logFile string, stderr io.Writer) (func(), error) {
	level := slog.LevelInfo
	if verbose {
		level = slog.LevelDebug
	}

	writer := stderr
	cleanup := func() {}
	if logFile != "" {
		if dir := filepath.Dir(logFile); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return cleanup, err
			}
		}
		f, err := os.OpenFile(logFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return cleanup, err
		}
		writer = io.MultiWriter(stderr, f)
		cleanup = func() { _ = f.Close() }
	}

	handler := slog.NewTextHandler(writer, &slog.HandlerOptions{Level: level})
	slog.SetDefault(slog.New(handler))
	return cleanup, nil
}

func buildTrafficReport(
	cfg config.Config,
	overrideDate *billing.Date,
	prevCycleFlag bool,
) (analytics.TrafficReport, error) {
	nowUTC := nowUTCFunc().UTC()
	resetTZ := cfg.ResetTZ
	if resetTZ == nil {
		resetTZ = time.UTC
	}
	reportTZ := cfg.EffectiveReportTZ()
	reportTZName := cfg.EffectiveReportTimezoneName()
	separateReportTZ := cfg.HasSeparateReportTimezone()

	nowInResetTZ := nowUTC.In(resetTZ)
	nowInReportTZ := nowUTC.In(reportTZ)

	var cycleRefDate billing.Date
	if overrideDate != nil {
		cycleRefDate = *overrideDate
	} else if !separateReportTZ {
		cycleRefDate = billing.ResolveReportDate(nowInResetTZ, cfg.ReportMode, nil)
	} else {
		cycleRefDate = billing.DateFromTime(nowInResetTZ)
	}

	currentCycle, err := billing.GetBillingCycle(cycleRefDate, cfg.ResetDay)
	if err != nil {
		return analytics.TrafficReport{}, fmt.Errorf("failed to resolve billing cycle: %w", err)
	}

	var targetCycle billing.BillingCycle
	var effectiveMode string
	var reportDay billing.Date
	var cycleEndExclUTC time.Time

	if prevCycleFlag {
		targetCycle = billing.GetPreviousBillingCycle(currentCycle)
		effectiveMode = "prev_cycle"
		reportDay = targetCycle.EndDate
	} else {
		targetCycle = currentCycle
		effectiveMode = cfg.ReportMode
		reportDay = billing.ResolveReportDate(nowInReportTZ, cfg.ReportMode, overrideDate)
		if overrideDate == nil {
			nextCycleEnd := targetCycle.EndDate.AddDays(1)
			cycleMaxEndExcl := time.Date(nextCycleEnd.Year, nextCycleEnd.Month, nextCycleEnd.Day, 0, 0, 0, 0, resetTZ).UTC()
			if cfg.ReportMode == "today" {
				cycleEndExclUTC = nowUTC
				if cycleMaxEndExcl.Before(cycleEndExclUTC) {
					cycleEndExclUTC = cycleMaxEndExcl
				}
			} else if cfg.ReportMode == "yesterday" && separateReportTZ {
				nextRep := reportDay.AddDays(1)
				repEndExcl := time.Date(nextRep.Year, nextRep.Month, nextRep.Day, 0, 0, 0, 0, reportTZ).UTC()
				cycleEndExclUTC = repEndExcl
				if cycleMaxEndExcl.Before(cycleEndExclUTC) {
					cycleEndExclUTC = cycleMaxEndExcl
				}
			}
		}
	}

	slog.Debug(fmt.Sprintf(
		"Resolved cycle=%s~%s (cutoff=%s, report_day=%s, reset_tz=%s, report_tz=%s, mode=%s)",
		targetCycle.StartDate,
		targetCycle.EndDate,
		targetCycle.ReferenceDate,
		reportDay,
		cfg.ResetTimezoneName,
		reportTZName,
		effectiveMode,
	))

	rawByIface, err := fetchRawInterfacesFunc(cfg.VnstatBin, cfg.Interfaces)
	if err != nil {
		return analytics.TrafficReport{}, fmt.Errorf("failed to read traffic from vnStat: %w", err)
	}

	ifaceResults, err := vnstat.AggregateRawInterfacesWithOptions(
		rawByIface,
		cfg.Interfaces,
		vnstat.AggregateOptions{
			CycleStart:           targetCycle.StartDate,
			CycleEnd:             targetCycle.ReferenceDate,
			CycleEndExclusiveUTC: cycleEndExclUTC,
			ResetTZ:              resetTZ,
			ReportDay:            reportDay,
			ReportTZ:             reportTZ,
			VnstatTZ:             cfg.VnstatTZ,
			TrendDays:            cfg.TrendDays,
			NowUTC:               nowUTC,
		},
	)
	if err != nil {
		return analytics.TrafficReport{}, fmt.Errorf("failed to aggregate traffic from vnStat: %w", err)
	}

	var prevCycleSummary *analytics.PrevCycleSummary
	if !prevCycleFlag && cfg.SendPrevCycleOnReset && targetCycle.IsResetDay() {
		prevCycle := billing.GetPreviousBillingCycle(targetCycle)
		prevIfaceResults, err := vnstat.AggregateRawInterfacesWithOptions(
			rawByIface,
			cfg.Interfaces,
			vnstat.AggregateOptions{
				CycleStart: prevCycle.StartDate,
				CycleEnd:   prevCycle.EndDate,
				ResetTZ:    resetTZ,
				ReportDay:  prevCycle.EndDate,
				ReportTZ:   resetTZ,
				VnstatTZ:   cfg.VnstatTZ,
				NowUTC:     nowUTC,
			},
		)
		if err != nil {
			return analytics.TrafficReport{}, fmt.Errorf("failed to aggregate previous cycle traffic: %w", err)
		}
		prevCycleSummary, err = analytics.BuildPrevCycleSummary(prevCycle, prevIfaceResults, cfg)
		if err != nil {
			return analytics.TrafficReport{}, fmt.Errorf("failed to build previous cycle summary: %w", err)
		}
	}

	report, err := analytics.BuildReportForDay(
		cfg,
		targetCycle,
		reportDay,
		ifaceResults,
		nowInReportTZ,
		effectiveMode,
		prevCycleSummary,
	)
	if err != nil {
		return analytics.TrafficReport{}, fmt.Errorf("failed to build traffic report: %w", err)
	}
	return report, nil
}

func executeOnce(
	cfg config.Config,
	activeChannels []string,
	lang string,
	dryRun bool,
	outputFormat string,
	overrideDate *billing.Date,
	prevCycleFlag bool,
	stdout io.Writer,
) int {
	report, err := buildTrafficReport(cfg, overrideDate, prevCycleFlag)
	if err != nil {
		slog.Error(err.Error())
		return 1
	}

	if dryRun {
		switch outputFormat {
		case "html":
			fmt.Fprintln(stdout, formatter.FormatHTMLEmail(report, lang))
		case "telegram":
			fmt.Fprintln(stdout, formatter.FormatTelegramHTML(report, lang))
		default:
			fmt.Fprintf(stdout, "Subject: %s\n\n", formatter.FormatSubject(report, lang))
			fmt.Fprintln(stdout, formatter.FormatPlainText(report, lang))
		}
		return 0
	}

	effectiveCfg := cfg
	effectiveCfg.ReportLang = lang
	if err := notifier.DispatchNotifications(effectiveCfg, report, activeChannels); err != nil {
		slog.Error(fmt.Sprintf("Notification delivery failed: %v", err))
		return 1
	}
	return 0
}

func buildCycleContext(
	cfg config.Config,
	rawByIface map[string]vnstat.Payload,
	nowUTC time.Time,
) *anomaly.CycleContext {
	nowInResetTZ := nowUTC.In(cfg.ResetTZ)
	today := billing.DateFromTime(nowInResetTZ)
	cycle, err := billing.GetBillingCycle(today, cfg.ResetDay)
	if err != nil {
		return nil
	}
	ifaceResults, err := vnstat.AggregateRawInterfaces(
		rawByIface,
		cfg.Interfaces,
		cycle.StartDate,
		cycle.ReferenceDate,
		cfg.ResetTZ,
		cfg.VnstatTZ,
		nowUTC,
	)
	if err != nil {
		return nil
	}
	var totalTB vnstat.TrafficBytes
	for _, r := range ifaceResults {
		totalTB = totalTB.Add(r.CycleTotal)
	}
	billBytes, err := analytics.BillableBytes(totalTB, cfg.BillingMode)
	if err != nil {
		return nil
	}
	cycleBillable := analytics.BytesToUnit(billBytes, cfg.UnitDivisor())
	ctx := &anomaly.CycleContext{
		CycleStart:    cycle.StartDate.String(),
		CycleEnd:      cycle.EndDate.String(),
		CycleBillable: cycleBillable,
		MonthlyLimit:  cfg.MonthlyLimit,
	}
	if cfg.MonthlyLimit > 0 {
		pct := (cycleBillable / cfg.MonthlyLimit) * 100.0
		ctx.UsagePct = &pct
	}
	return ctx
}

func evaluateAnomalyEvent(
	cfg config.Config,
	store *anomaly.StateStore,
	persistState bool,
) (anomaly.State, anomaly.AlertEvent, error) {
	nowUTC := nowUTCFunc()

	rawByIface, err := fetchRawInterfacesFunc(cfg.VnstatBin, cfg.Interfaces)
	if err != nil {
		return anomaly.State{}, anomaly.AlertEvent{}, fmt.Errorf("failed to read traffic from vnStat: %w", err)
	}

	series, err := vnstat.ExtractRawSeries(rawByIface, cfg.Interfaces, cfg.VnstatTZ)
	if err != nil {
		return anomaly.State{}, anomaly.AlertEvent{}, fmt.Errorf("failed to parse vnStat time-series: %w", err)
	}

	cycleCtx := buildCycleContext(cfg, rawByIface, nowUTC)

	eval, err := anomaly.Evaluate(cfg, series, cycleCtx, nowUTC)
	if err != nil {
		return anomaly.State{}, anomaly.AlertEvent{}, fmt.Errorf("anomaly evaluation failed: %w", err)
	}

	if eval.FallbackToHourly {
		slog.Warn("vnStat returned no 5-minute buckets; fell back to hourly granularity (1h window).")
	}

	var prevState anomaly.State
	if store != nil {
		var loadErr error
		prevState, loadErr = store.Load()
		if loadErr != nil {
			slog.Warn(fmt.Sprintf("Failed to load anomaly state (%v); resetting state.", loadErr))
			prevState = anomaly.State{}
		}
	}

	nextState, event := anomaly.EvaluateTransition(prevState, eval, cfg.Anomaly, nowUTC)
	if persistState && store != nil {
		if err := store.Save(nextState); err != nil {
			slog.Warn(fmt.Sprintf("Failed to persist anomaly state to %q: %v (continuing with in-memory state).", store.Path(), err))
		}
	}
	return nextState, event, nil
}

func buildTelegramBotHandler(
	cfg config.Config,
	lang string,
	overrideDate *billing.Date,
	prevCycle bool,
	store *anomaly.StateStore,
) notifier.TelegramActionHandler {
	return func(_ context.Context, action string) (notifier.TelegramActionResult, error) {
		switch action {
		case notifier.BotActionHelp:
			return notifier.TelegramActionResult{
				HTML:        formatter.FormatTelegramHelp(cfg.ServerName, lang),
				ReplyMarkup: notifier.ReportInlineKeyboard(cfg.ReportMode, lang),
			}, nil
		case notifier.BotActionAnomaly:
			// Read-only diagnostic check so interactive TG queries do not mutate daemon cooldown/hit counters.
			_, event, err := evaluateAnomalyEvent(cfg, store, false)
			if err != nil {
				return notifier.TelegramActionResult{}, err
			}
			return notifier.TelegramActionResult{
				HTML:        formatter.FormatAnomalyDiagnosticTelegramHTML(event, lang),
				ReplyMarkup: notifier.AnomalyInlineKeyboard(lang),
			}, nil
		case notifier.BotActionToday:
			c := cfg
			c.ReportMode = "today"
			report, err := buildTrafficReport(c, nil, false)
			if err != nil {
				return notifier.TelegramActionResult{}, err
			}
			return notifier.TelegramActionResult{
				HTML:        formatter.FormatTelegramHTML(report, lang),
				ReplyMarkup: notifier.ReportInlineKeyboard(report.ReportMode, lang),
			}, nil
		case notifier.BotActionYesterday:
			c := cfg
			c.ReportMode = "yesterday"
			report, err := buildTrafficReport(c, nil, false)
			if err != nil {
				return notifier.TelegramActionResult{}, err
			}
			return notifier.TelegramActionResult{
				HTML:        formatter.FormatTelegramHTML(report, lang),
				ReplyMarkup: notifier.ReportInlineKeyboard(report.ReportMode, lang),
			}, nil
		case notifier.BotActionPrevCycle:
			report, err := buildTrafficReport(cfg, nil, true)
			if err != nil {
				return notifier.TelegramActionResult{}, err
			}
			return notifier.TelegramActionResult{
				HTML:        formatter.FormatTelegramHTML(report, lang),
				ReplyMarkup: notifier.ReportInlineKeyboard(report.ReportMode, lang),
			}, nil
		default:
			report, err := buildTrafficReport(cfg, overrideDate, prevCycle)
			if err != nil {
				return notifier.TelegramActionResult{}, err
			}
			return notifier.TelegramActionResult{
				HTML:        formatter.FormatTelegramHTML(report, lang),
				ReplyMarkup: notifier.ReportInlineKeyboard(report.ReportMode, lang),
			}, nil
		}
	}
}

func executeAnomalyCheck(
	cfg config.Config,
	anomalyChannels []string,
	lang string,
	dryRun bool,
	outputFormat string,
	store *anomaly.StateStore,
	stdout io.Writer,
) int {
	_, event, err := evaluateAnomalyEvent(cfg, store, !dryRun)
	if err != nil {
		slog.Error(fmt.Sprintf("Anomaly check failed: %v", err))
		return 1
	}
	eval := event.Evaluation

	if dryRun {
		if event.Action == anomaly.ActionAlert || event.Action == anomaly.ActionRecovery {
			switch outputFormat {
			case "html":
				fmt.Fprintln(stdout, formatter.FormatAnomalyHTMLEmail(event, lang))
			case "telegram":
				fmt.Fprintln(stdout, formatter.FormatAnomalyTelegramHTML(event, lang))
			default:
				fmt.Fprintf(stdout, "Subject: %s\n\n", formatter.FormatAnomalySubject(event, lang))
				fmt.Fprintln(stdout, formatter.FormatAnomalyPlainText(event, lang))
			}
		} else {
			fmt.Fprintln(stdout, formatter.FormatAnomalyCheckDiagnostic(event, lang))
		}
		return 0
	}

	switch event.Action {
	case anomaly.ActionAlert, anomaly.ActionRecovery:
		effectiveCfg := cfg
		effectiveCfg.ReportLang = lang
		if err := notifier.DispatchAnomalyNotifications(effectiveCfg, event, anomalyChannels); err != nil {
			slog.Error(fmt.Sprintf("Anomaly %s notification delivery failed: %v", event.Action, err))
			return 1
		}
		slog.Info(fmt.Sprintf(
			"Anomaly %s dispatched (reason=%s, window=%s, traffic=%.2f %s, baseline=%.2f %s).",
			event.Action, event.Reason, anomaly.FormatDurationCompact(eval.Window),
			eval.CurrentWindow.Billable, eval.TrafficUnit, eval.BaselineMedian, eval.TrafficUnit,
		))
	case anomaly.ActionSuppress:
		slog.Info(fmt.Sprintf(
			"Anomaly ongoing but suppressed within cooldown (window=%s, traffic=%.2f %s, baseline=%.2f %s).",
			anomaly.FormatDurationCompact(eval.Window),
			eval.CurrentWindow.Billable, eval.TrafficUnit, eval.BaselineMedian, eval.TrafficUnit,
		))
	default:
		if eval.SkippedReason == "stale_data" || eval.SkippedReason == "no_data" {
			slog.Warn(fmt.Sprintf("Anomaly check skipped (%s).", eval.SkippedReason))
		} else {
			slog.Debug(fmt.Sprintf(
				"Anomaly check %s (window=%s, traffic=%.2f %s, baseline=%.2f %s, samples=%d).",
				event.Reason, anomaly.FormatDurationCompact(eval.Window),
				eval.CurrentWindow.Billable, eval.TrafficUnit, eval.BaselineMedian, eval.TrafficUnit, eval.BaselineSamples,
			))
		}
	}

	return 0
}

// Run parses CLI arguments, loads configuration, and executes a single report, anomaly check, or daemon scheduler.
func Run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("vnstat-reporter", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var (
		showVersion  bool
		envPath      string
		dryRun       bool
		formatFlag   string
		dateFlag     string
		prevCycle    bool
		channels     channelFlag
		langFlag     string
		daemonMode   bool
		checkAnomaly bool
		verbose      bool
	)

	fs.BoolVar(&showVersion, "version", false, "Show program's version number and exit.")
	fs.StringVar(&envPath, "env", "", "Path to custom .env file.")
	fs.BoolVar(&dryRun, "dry-run", false, "Print the formatted report/alert to stdout without sending any notifications.")
	fs.StringVar(&formatFlag, "format", "text", "Preview output format when using --dry-run (text, html, telegram).")
	fs.StringVar(&dateFlag, "date", "", "Override report cutoff date in YYYY-MM-DD (interpreted in RESET_TIMEZONE / REPORT_TIMEZONE).")
	fs.BoolVar(&prevCycle, "prev-cycle", false, "Generate a closing report for the previous complete billing cycle.")
	fs.Var(&channels, "channel", fmt.Sprintf("Override notification channel(s) (%s; comma-separated or repeatable).", strings.Join(config.ValidChannels, ", ")))
	fs.StringVar(&langFlag, "lang", "", "Override report language (zh or en).")
	fs.BoolVar(&daemonMode, "daemon", false, "Run continuously using the built-in timezone-aware scheduler (SCHEDULE_TIME in REPORT_TIMEZONE, plus anomaly monitor if ANOMALY_ENABLED=true).")
	fs.BoolVar(&checkAnomaly, "check-anomaly", false, "Run a single real-time traffic anomaly check and exit (ideal for Cron or --dry-run testing).")
	fs.BoolVar(&verbose, "verbose", false, "Enable verbose debug logging.")
	fs.BoolVar(&verbose, "v", false, "Enable verbose debug logging (shorthand).")

	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: vnstat-reporter [-h] [--version] [--env ENV] [--dry-run]")
		fmt.Fprintln(stderr, "                       [--format {text,html,telegram}] [--date DATE]")
		fmt.Fprintln(stderr, "                       [--prev-cycle] [--channel CHANNEL] [--lang {zh,en}]")
		fmt.Fprintln(stderr, "                       [--check-anomaly] [--daemon] [-v]")
		fmt.Fprintln(stderr, "")
		fmt.Fprintln(stderr, "Timezone-aware server network traffic daily report, billing cycle, and real-time anomaly monitor built on vnStat.")
		fmt.Fprintln(stderr, "")
		fmt.Fprintln(stderr, "options:")
		fs.PrintDefaults()
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	if showVersion {
		fmt.Fprintf(stdout, "vnstat-reporter %s\n", version.Version)
		return 0
	}

	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "Unexpected positional argument(s): %s\n", strings.Join(fs.Args(), " "))
		return 2
	}

	if checkAnomaly && daemonMode {
		fmt.Fprintln(stderr, "Argument error: --check-anomaly cannot be combined with --daemon.")
		return 2
	}

	if !slices.Contains(validFormats, formatFlag) {
		fmt.Fprintf(stderr, "Invalid --format %q: choose from %v\n", formatFlag, validFormats)
		return 2
	}

	if langFlag != "" && !slices.Contains(config.ValidLangs, langFlag) {
		fmt.Fprintf(stderr, "Invalid --lang %q: choose from %v\n", langFlag, config.ValidLangs)
		return 2
	}

	var overrideDate *billing.Date
	if dateFlag != "" {
		parsed, err := billing.ParseDate(dateFlag)
		if err != nil {
			fmt.Fprintf(stderr, "Argument error: %v\n", err)
			return 2
		}
		overrideDate = &parsed
	}

	cfg, err := config.Load(envPath, false)
	if err != nil {
		fmt.Fprintf(stderr, "Configuration error: %v\n", err)
		return 2
	}

	cleanupLog, err := configureLogging(verbose, cfg.LogFile, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "Failed to initialize log file %q: %v\n", cfg.LogFile, err)
		return 2
	}
	defer cleanupLog()

	lang := cfg.ReportLang
	if langFlag != "" {
		lang = langFlag
	}

	var selectedChannels []string
	if channels.set {
		selectedChannels = channels.values
	}

	statePath := anomaly.ResolveStatePath(cfg.Anomaly.StateFile, cfg.ServerName)
	anomalyStore := anomaly.NewStateStore(statePath)

	if checkAnomaly {
		if cfg.Anomaly.Multiplier == 0 && cfg.Anomaly.AbsLimit == 0 {
			slog.Error("Configuration error: --check-anomaly requires either ANOMALY_MULTIPLIER > 0 or ANOMALY_ABS_LIMIT > 0.")
			return 2
		}
		var anomalyChannels []string
		if !dryRun {
			anomalyChannels, err = cfg.ResolveAnomalyChannels(selectedChannels)
			if err != nil {
				slog.Error(fmt.Sprintf("Configuration error: %v", err))
				return 2
			}
		}
		return executeAnomalyCheck(cfg, anomalyChannels, lang, dryRun, formatFlag, anomalyStore, stdout)
	}

	var activeChannels []string
	var anomalyChannels []string
	if !dryRun {
		activeChannels, err = cfg.ValidateChannels(selectedChannels)
		if err != nil {
			slog.Error(fmt.Sprintf("Configuration error: %v", err))
			return 2
		}
		if daemonMode && cfg.Anomaly.Enabled {
			anomalyChannels, err = cfg.ResolveAnomalyChannels(selectedChannels)
			if err != nil {
				slog.Error(fmt.Sprintf("Configuration error: %v", err))
				return 2
			}
		}
	}

	runJob := func() int {
		return executeOnce(
			cfg,
			activeChannels,
			lang,
			dryRun,
			formatFlag,
			overrideDate,
			prevCycle,
			stdout,
		)
	}

	if daemonMode {
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
		defer stop()

		opts := scheduler.DaemonOptions{
			RunReport:     runJob,
			Location:      cfg.EffectiveReportTZ(),
			TimezoneName:  cfg.EffectiveReportTimezoneName(),
			ScheduleTimes: cfg.ScheduleTimes,
			RunOnStart:    cfg.RunOnStart,
		}
		if cfg.Anomaly.Enabled {
			opts.AnomalyInterval = cfg.Anomaly.CheckInterval
			opts.AnomalySummary = fmt.Sprintf(
				"interval=%s, window=%s, baseline=%dh, multiplier=%.1fx, min=%.2f %s, cooldown=%s, channels=%s",
				anomaly.FormatDurationCompact(cfg.Anomaly.CheckInterval),
				anomaly.FormatDurationCompact(cfg.Anomaly.Window),
				cfg.Anomaly.BaselineHours,
				cfg.Anomaly.Multiplier,
				cfg.Anomaly.MinTraffic,
				cfg.TrafficUnit,
				anomaly.FormatDurationCompact(cfg.Anomaly.Cooldown),
				strings.Join(anomalyChannels, ","),
			)
			opts.AnomalyCheck = func() int {
				return executeAnomalyCheck(cfg, anomalyChannels, lang, dryRun, formatFlag, anomalyStore, stdout)
			}
		}
		if !dryRun && cfg.Telegram.IsConfigured() && cfg.Telegram.Interactive &&
			(slices.Contains(activeChannels, "telegram") || slices.Contains(anomalyChannels, "telegram")) {
			botHandler := buildTelegramBotHandler(cfg, lang, overrideDate, prevCycle, anomalyStore)
			opts.BackgroundPoll = func(pollCtx context.Context) {
				notifier.RunTelegramBot(pollCtx, cfg.Telegram, lang, botHandler)
			}
		}
		return scheduler.RunDaemonWithOptions(ctx, opts)
	}

	return runJob()
}
