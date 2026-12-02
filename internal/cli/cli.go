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
	"github.com/wade6716/vnstat-reporter/internal/billing"
	"github.com/wade6716/vnstat-reporter/internal/config"
	"github.com/wade6716/vnstat-reporter/internal/formatter"
	"github.com/wade6716/vnstat-reporter/internal/notifier"
	"github.com/wade6716/vnstat-reporter/internal/scheduler"
	"github.com/wade6716/vnstat-reporter/internal/version"
	"github.com/wade6716/vnstat-reporter/internal/vnstat"
)

var validFormats = []string{"text", "html", "telegram"}

// fetchRawInterfacesFunc is overridable in unit tests.
var fetchRawInterfacesFunc = vnstat.FetchRawInterfaces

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
	nowUTC := time.Now().UTC()
	nowInResetTZ := nowUTC.In(cfg.ResetTZ)
	reportDate := billing.ResolveReportDate(nowInResetTZ, cfg.ReportMode, overrideDate)

	currentCycle, err := billing.GetBillingCycle(reportDate, cfg.ResetDay)
	if err != nil {
		slog.Error(fmt.Sprintf("Failed to resolve billing cycle: %v", err))
		return 1
	}

	var targetCycle billing.BillingCycle
	var effectiveMode string
	if prevCycleFlag {
		targetCycle = billing.GetPreviousBillingCycle(currentCycle)
		effectiveMode = "prev_cycle"
	} else {
		targetCycle = currentCycle
		effectiveMode = cfg.ReportMode
	}

	slog.Debug(fmt.Sprintf(
		"Resolved cycle=%s~%s (cutoff=%s, tz=%s, mode=%s)",
		targetCycle.StartDate,
		targetCycle.EndDate,
		targetCycle.ReferenceDate,
		cfg.ResetTimezoneName,
		effectiveMode,
	))

	rawByIface, err := fetchRawInterfacesFunc(cfg.VnstatBin, cfg.Interfaces)
	if err != nil {
		slog.Error(fmt.Sprintf("Failed to read traffic from vnStat: %v", err))
		return 1
	}

	ifaceResults, err := vnstat.AggregateRawInterfaces(
		rawByIface,
		cfg.Interfaces,
		targetCycle.StartDate,
		targetCycle.ReferenceDate,
		cfg.ResetTZ,
		cfg.VnstatTZ,
		nowUTC,
	)
	if err != nil {
		slog.Error(fmt.Sprintf("Failed to aggregate traffic from vnStat: %v", err))
		return 1
	}

	var prevCycleSummary *analytics.PrevCycleSummary
	if !prevCycleFlag && cfg.SendPrevCycleOnReset && targetCycle.IsResetDay() {
		prevCycle := billing.GetPreviousBillingCycle(targetCycle)
		prevIfaceResults, err := vnstat.AggregateRawInterfaces(
			rawByIface,
			cfg.Interfaces,
			prevCycle.StartDate,
			prevCycle.EndDate,
			cfg.ResetTZ,
			cfg.VnstatTZ,
			nowUTC,
		)
		if err != nil {
			slog.Error(fmt.Sprintf("Failed to aggregate previous cycle traffic: %v", err))
			return 1
		}
		prevCycleSummary, err = analytics.BuildPrevCycleSummary(prevCycle, prevIfaceResults, cfg)
		if err != nil {
			slog.Error(fmt.Sprintf("Failed to build previous cycle summary: %v", err))
			return 1
		}
	}

	report, err := analytics.BuildReport(
		cfg,
		targetCycle,
		ifaceResults,
		nowInResetTZ,
		effectiveMode,
		prevCycleSummary,
	)
	if err != nil {
		slog.Error(fmt.Sprintf("Failed to build traffic report: %v", err))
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

// Run parses CLI arguments, loads configuration, and executes a single report or daemon scheduler.
func Run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("vnstat-reporter", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var (
		showVersion bool
		envPath     string
		dryRun      bool
		formatFlag  string
		dateFlag    string
		prevCycle   bool
		channels    channelFlag
		langFlag    string
		daemonMode  bool
		verbose     bool
	)

	fs.BoolVar(&showVersion, "version", false, "Show program's version number and exit.")
	fs.StringVar(&envPath, "env", "", "Path to custom .env file.")
	fs.BoolVar(&dryRun, "dry-run", false, "Print the formatted report to stdout without sending any notifications.")
	fs.StringVar(&formatFlag, "format", "text", "Preview output format when using --dry-run (text, html, telegram).")
	fs.StringVar(&dateFlag, "date", "", "Override report cutoff date in YYYY-MM-DD (interpreted in RESET_TIMEZONE).")
	fs.BoolVar(&prevCycle, "prev-cycle", false, "Generate a closing report for the previous complete billing cycle.")
	fs.Var(&channels, "channel", fmt.Sprintf("Override notification channel(s) (%s; comma-separated or repeatable).", strings.Join(config.ValidChannels, ", ")))
	fs.StringVar(&langFlag, "lang", "", "Override report language (zh or en).")
	fs.BoolVar(&daemonMode, "daemon", false, "Run continuously using the built-in timezone-aware scheduler (SCHEDULE_TIME in RESET_TIMEZONE).")
	fs.BoolVar(&verbose, "verbose", false, "Enable verbose debug logging.")
	fs.BoolVar(&verbose, "v", false, "Enable verbose debug logging (shorthand).")

	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: vnstat-reporter [-h] [--version] [--env ENV] [--dry-run]")
		fmt.Fprintln(stderr, "                       [--format {text,html,telegram}] [--date DATE]")
		fmt.Fprintln(stderr, "                       [--prev-cycle] [--channel CHANNEL] [--lang {zh,en}]")
		fmt.Fprintln(stderr, "                       [--daemon] [-v]")
		fmt.Fprintln(stderr, "")
		fmt.Fprintln(stderr, "Timezone-aware server network traffic daily report and billing cycle monitor built on vnStat.")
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

	var activeChannels []string
	if !dryRun {
		activeChannels, err = cfg.ValidateChannels(selectedChannels)
		if err != nil {
			slog.Error(fmt.Sprintf("Configuration error: %v", err))
			return 2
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
		return scheduler.RunDaemon(
			ctx,
			runJob,
			cfg.ResetTZ,
			cfg.ResetTimezoneName,
			cfg.ScheduleTimes,
			cfg.RunOnStart,
		)
	}

	return runJob()
}
