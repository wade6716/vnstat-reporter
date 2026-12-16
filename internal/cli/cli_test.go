package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/wade6716/vnstat-reporter/internal/anomaly"
	"github.com/wade6716/vnstat-reporter/internal/config"
	"github.com/wade6716/vnstat-reporter/internal/notifier"
	"github.com/wade6716/vnstat-reporter/internal/version"
	"github.com/wade6716/vnstat-reporter/internal/vnstat"
)

const gib int64 = 1024 * 1024 * 1024

func intPtr(v int) *int { return &v }

func TestCLIVersionAndHelp(t *testing.T) {
	var stdout, stderr bytes.Buffer
	rc := Run([]string{"--version"}, &stdout, &stderr)
	if rc != 0 {
		t.Fatalf("--version rc = %d, want 0", rc)
	}
	want := "vnstat-reporter " + version.Version
	if strings.TrimSpace(stdout.String()) != want {
		t.Errorf("--version stdout = %q, want %q", stdout.String(), want)
	}

	stdout.Reset()
	stderr.Reset()
	rc = Run([]string{"--help"}, &stdout, &stderr)
	if rc != 0 {
		t.Fatalf("--help rc = %d, want 0", rc)
	}
	if !strings.Contains(stderr.String(), "--check-anomaly") {
		t.Errorf("--help stderr did not contain --check-anomaly: %q", stderr.String())
	}

	// Mutually exclusive flags
	stdout.Reset()
	stderr.Reset()
	if rc := Run([]string{"--check-anomaly", "--daemon"}, &stdout, &stderr); rc != 2 {
		t.Errorf("--check-anomaly --daemon rc = %d, want 2", rc)
	}
}

func TestCLIDryRunFormats(t *testing.T) {
	origFetch := fetchRawInterfacesFunc
	t.Cleanup(func() { fetchRawInterfacesFunc = origFetch })

	fetchRawInterfacesFunc = func(_ string, _ []string) (map[string]vnstat.Payload, error) {
		return map[string]vnstat.Payload{
			"eth0": {
				JSONVersion: "2",
				Interfaces: []vnstat.InterfacePayload{
					{
						Name: "eth0",
						Traffic: &vnstat.TrafficPayload{
							Day: []vnstat.DayEntry{
								{Date: &vnstat.DatePayload{Year: intPtr(2026), Month: intPtr(12), Day: intPtr(1)}, Rx: 12 * gib, Tx: 8 * gib},
								{Date: &vnstat.DatePayload{Year: intPtr(2026), Month: intPtr(12), Day: intPtr(2)}, Rx: 15 * gib, Tx: 5 * gib},
							},
						},
					},
				},
			},
		}, nil
	}

	tmpDir := t.TempDir()
	envFile := filepath.Join(tmpDir, ".env")
	content := strings.Join([]string{
		"SERVER_NAME=demo-box",
		"TRAFFIC_INTERFACE=eth0",
		"RESET_DAY=1",
		"RESET_TIMEZONE=Asia/Shanghai",
		"VNSTAT_TIMEZONE=Asia/Shanghai",
		"MONTHLY_LIMIT=200",
	}, "\n") + "\n"
	if err := os.WriteFile(envFile, []byte(content), 0o600); err != nil {
		t.Fatalf("write env: %v", err)
	}

	for _, k := range []string{
		"SERVER_NAME", "TRAFFIC_INTERFACE", "RESET_DAY", "RESET_TIMEZONE", "REPORT_TIMEZONE",
		"VNSTAT_TIMEZONE", "MONTHLY_LIMIT", "REPORT_LANG", "REPORT_MODE", "TREND_DAYS", "SEND_PREV_CYCLE_ON_RESET",
	} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}

	for _, fmtName := range []string{"text", "html", "telegram"} {
		var stdout, stderr bytes.Buffer
		rc := Run([]string{
			"--env", envFile,
			"--dry-run",
			"--format", fmtName,
			"--date", "2026-12-02",
		}, &stdout, &stderr)
		if rc != 0 {
			t.Fatalf("--dry-run format=%s rc = %d, stderr=%s", fmtName, rc, stderr.String())
		}
		out := stdout.String()
		if !strings.Contains(out, "demo-box") || !strings.Contains(out, "40.00") {
			t.Errorf("format=%s output missing expected fields:\n%s", fmtName, out)
		}
	}
}

func TestCLICheckAnomalyDryRunNormalAndSurge(t *testing.T) {
	origFetch := fetchRawInterfacesFunc
	origNow := nowUTCFunc
	t.Cleanup(func() {
		fetchRawInterfacesFunc = origFetch
		nowUTCFunc = origNow
	})

	now := time.Date(2026, time.December, 7, 14, 15, 0, 0, time.UTC)
	nowUTCFunc = func() time.Time { return now }

	buildFiveMinPayload := func(spikeLastWindow bool) map[string]vnstat.Payload {
		entries := make([]vnstat.HourEntry, 0, 36)
		start := now.Add(-36 * 5 * time.Minute)
		for i := 0; i < 36; i++ {
			ts := start.Add(time.Duration(i) * 5 * time.Minute)
			y, m, d := ts.Year(), int(ts.Month()), ts.Day()
			hr, mn := ts.Hour(), ts.Minute()
			rx := int64(100 * 1024 * 1024) // 100 MiB per 5m
			tx := int64(50 * 1024 * 1024)
			if spikeLastWindow && i >= 33 {
				rx = 2 * gib
				tx = 1 * gib
			}
			entries = append(entries, vnstat.HourEntry{
				Date: &vnstat.DatePayload{Year: &y, Month: &m, Day: &d},
				Time: &vnstat.TimePayload{Hour: &hr, Minute: &mn},
				Rx:   rx,
				Tx:   tx,
			})
		}
		return map[string]vnstat.Payload{
			"eth0": {
				JSONVersion: "2",
				Interfaces: []vnstat.InterfacePayload{
					{
						Name: "eth0",
						Traffic: &vnstat.TrafficPayload{
							FiveMinute: entries,
							Day: []vnstat.DayEntry{
								{Date: &vnstat.DatePayload{Year: intPtr(2026), Month: intPtr(12), Day: intPtr(7)}, Rx: 20 * gib, Tx: 10 * gib},
							},
						},
					},
				},
			},
		}
	}

	tmpDir := t.TempDir()
	stateFile := filepath.Join(tmpDir, "anomaly-state.json")
	envFile := filepath.Join(tmpDir, ".env")
	content := strings.Join([]string{
		"SERVER_NAME=anomaly-box",
		"TRAFFIC_INTERFACE=eth0",
		"RESET_DAY=1",
		"RESET_TIMEZONE=UTC",
		"VNSTAT_TIMEZONE=UTC",
		"MONTHLY_LIMIT=500",
		"ANOMALY_WINDOW=15m",
		"ANOMALY_MULTIPLIER=5.0",
		"ANOMALY_MIN_TRAFFIC=1.0",
		"ANOMALY_STATE_FILE=" + stateFile,
	}, "\n") + "\n"
	if err := os.WriteFile(envFile, []byte(content), 0o600); err != nil {
		t.Fatalf("write env: %v", err)
	}

	for _, k := range []string{
		"SERVER_NAME", "TRAFFIC_INTERFACE", "RESET_DAY", "RESET_TIMEZONE", "REPORT_TIMEZONE", "VNSTAT_TIMEZONE",
		"MONTHLY_LIMIT", "ANOMALY_WINDOW", "ANOMALY_MULTIPLIER", "ANOMALY_MIN_TRAFFIC",
		"ANOMALY_STATE_FILE", "REPORT_LANG",
	} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}

	// Normal traffic -> diagnostic output, no state file written during --dry-run
	fetchRawInterfacesFunc = func(_ string, _ []string) (map[string]vnstat.Payload, error) {
		return buildFiveMinPayload(false), nil
	}
	var stdout, stderr bytes.Buffer
	rc := Run([]string{"--env", envFile, "--check-anomaly", "--dry-run", "--lang", "en"}, &stdout, &stderr)
	if rc != 0 {
		t.Fatalf("--check-anomaly normal rc = %d, stderr=%s", rc, stderr.String())
	}
	if !strings.Contains(stdout.String(), "OK (no anomaly detected)") {
		t.Errorf("expected OK diagnostic, got:\n%s", stdout.String())
	}
	if _, err := os.Stat(stateFile); !os.IsNotExist(err) {
		t.Errorf("--dry-run must not write state file")
	}

	// Spiked traffic -> full alert preview in all 3 formats
	fetchRawInterfacesFunc = func(_ string, _ []string) (map[string]vnstat.Payload, error) {
		return buildFiveMinPayload(true), nil
	}
	for _, fmtName := range []string{"text", "html", "telegram"} {
		stdout.Reset()
		stderr.Reset()
		rc := Run([]string{
			"--env", envFile,
			"--check-anomaly",
			"--dry-run",
			"--format", fmtName,
			"--lang", "zh",
		}, &stdout, &stderr)
		if rc != 0 {
			t.Fatalf("--check-anomaly surge format=%s rc = %d, stderr=%s", fmtName, rc, stderr.String())
		}
		out := stdout.String()
		if !strings.Contains(out, "anomaly-box") || !strings.Contains(out, "9.00 GiB") {
			t.Errorf("format=%s surge output missing expected data:\n%s", fmtName, out)
		}
	}
}

func TestCLIDecoupledResetAndReportTimezoneBoundary(t *testing.T) {
	origFetch := fetchRawInterfacesFunc
	origNow := nowUTCFunc
	t.Cleanup(func() {
		fetchRawInterfacesFunc = origFetch
		nowUTCFunc = origNow
	})

	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("load Asia/Shanghai: %v", err)
	}

	// Hourly entries in UTC from 2026-12-18 00:00 UTC to 2026-12-23 07:00 UTC:
	// - Beijing 12-19 (Dec 18 16:00..Dec 19 15:00): 1 GiB/h -> 24.00 GiB
	// - Beijing 12-20 (Dec 19 16:00..Dec 20 15:00): 2 GiB/h -> 48.00 GiB
	// - Beijing 12-21 (Dec 20 16:00..Dec 21 15:00): 3 GiB/h -> 72.00 GiB
	// - Beijing 12-22:
	//     Dec 21 16:00..23:00 (8h, before Dec 22 00:00 UTC): 4 GiB/h -> 32.00 GiB
	//     Dec 22 00:00..04:00 (5h, old Toronto cycle):      4 GiB/h -> 20.00 GiB
	//     Dec 22 05:00..15:00 (11h, new Toronto cycle):     5 GiB/h -> 55.00 GiB  (Full Beijing 12-22 = 107.00 GiB)
	// - Beijing 12-23 (Dec 22 16:00..23:00, 8h before Dec 23 00:00 UTC): 6 GiB/h -> 48.00 GiB
	// - Dec 23 00:00..07:00: 100 GiB/h (future relative to test nowUTC)
	torontoResetUTC := time.Date(2026, time.December, 22, 5, 0, 0, 0, time.UTC)
	var hours []vnstat.HourEntry
	hStart := time.Date(2026, time.December, 18, 0, 0, 0, 0, time.UTC)
	hEnd := time.Date(2026, time.December, 23, 8, 0, 0, 0, time.UTC)
	for ts := hStart; ts.Before(hEnd); ts = ts.Add(time.Hour) {
		y, m, d := ts.Year(), int(ts.Month()), ts.Day()
		hr := ts.Hour()
		cst := ts.In(shanghai)
		var rx int64
		switch {
		case !ts.Before(time.Date(2026, time.December, 23, 0, 0, 0, 0, time.UTC)):
			rx = 100 * gib
		case cst.Day() == 23:
			rx = 6 * gib
		case cst.Day() == 22 && !ts.Before(torontoResetUTC):
			rx = 5 * gib
		case cst.Day() == 22:
			rx = 4 * gib
		case cst.Day() == 21:
			rx = 3 * gib
		case cst.Day() == 20:
			rx = 2 * gib
		default:
			rx = 1 * gib
		}
		hours = append(hours, vnstat.HourEntry{
			Date: &vnstat.DatePayload{Year: &y, Month: &m, Day: &d},
			Time: &vnstat.TimePayload{Hour: &hr, Minute: intPtr(0)},
			Rx:   rx,
		})
	}

	// Daily records sum for 2026-11-22 ~ 2026-12-21 = 10 + 20 + 24 + 24 + 24 = 102.00 GiB (daily_approx).
	// Dec 22 UTC daily decoy (48 GiB) must NOT enter previous cycle 11-22 ~ 12-21.
	fetchRawInterfacesFunc = func(_ string, _ []string) (map[string]vnstat.Payload, error) {
		return map[string]vnstat.Payload{
			"eth0": {
				JSONVersion: "2",
				Interfaces: []vnstat.InterfacePayload{
					{
						Name: "eth0",
						Traffic: &vnstat.TrafficPayload{
							Day: []vnstat.DayEntry{
								{Date: &vnstat.DatePayload{Year: intPtr(2026), Month: intPtr(11), Day: intPtr(22)}, Rx: 10 * gib},
								{Date: &vnstat.DatePayload{Year: intPtr(2026), Month: intPtr(12), Day: intPtr(10)}, Rx: 20 * gib},
								{Date: &vnstat.DatePayload{Year: intPtr(2026), Month: intPtr(12), Day: intPtr(19)}, Rx: 24 * gib},
								{Date: &vnstat.DatePayload{Year: intPtr(2026), Month: intPtr(12), Day: intPtr(20)}, Rx: 24 * gib},
								{Date: &vnstat.DatePayload{Year: intPtr(2026), Month: intPtr(12), Day: intPtr(21)}, Rx: 24 * gib},
								{Date: &vnstat.DatePayload{Year: intPtr(2026), Month: intPtr(12), Day: intPtr(22)}, Rx: 48 * gib},
							},
							Hour: hours,
						},
					},
				},
			},
		}, nil
	}

	tmpDir := t.TempDir()
	envFile := filepath.Join(tmpDir, ".env")
	content := strings.Join([]string{
		"SERVER_NAME=ca-node",
		"TRAFFIC_INTERFACE=eth0",
		"RESET_DAY=22",
		"RESET_TIMEZONE=America/Toronto",
		"REPORT_TIMEZONE=Asia/Shanghai",
		"VNSTAT_TIMEZONE=UTC",
		"REPORT_MODE=today",
		"SEND_PREV_CYCLE_ON_RESET=true",
		"TREND_DAYS=4",
		"MONTHLY_LIMIT=500",
		"BILLING_MODE=both",
		"TRAFFIC_UNIT=GiB",
		"REPORT_LANG=zh",
	}, "\n") + "\n"
	if err := os.WriteFile(envFile, []byte(content), 0o600); err != nil {
		t.Fatalf("write env: %v", err)
	}

	for _, k := range []string{
		"SERVER_NAME", "TRAFFIC_INTERFACE", "RESET_DAY", "RESET_TIMEZONE", "REPORT_TIMEZONE",
		"VNSTAT_TIMEZONE", "REPORT_MODE", "SEND_PREV_CYCLE_ON_RESET", "TREND_DAYS",
		"MONTHLY_LIMIT", "BILLING_MODE", "TRAFFIC_UNIT", "REPORT_LANG",
	} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}

	// Case 1: 2026-12-22 08:00 CST (Toronto 2026-12-21 19:00 EST) -> still old cycle 11-22 ~ 12-21, no reset yet.
	nowUTCFunc = func() time.Time { return time.Date(2026, time.December, 22, 0, 0, 0, 0, time.UTC) }
	var stdout, stderr bytes.Buffer
	rc := Run([]string{"--env", envFile, "--dry-run"}, &stdout, &stderr)
	if rc != 0 {
		t.Fatalf("case 1 rc = %d, stderr=%s", rc, stderr.String())
	}
	out1 := stdout.String()
	for _, want := range []string{
		"计费周期: 2026-11-22 ~ 2026-12-21",
		"统计截止: 2026-12-22",
		"重置时区: America/Toronto",
		"统计时区: Asia/Shanghai",
		"单日统计 (2026-12-22)",
		"计费流量: 32.00 GiB",
		"HourlyDays 35",
		"生成时间: 2026-12-22 08:00:00 CST",
	} {
		if !strings.Contains(out1, want) {
			t.Errorf("case 1 missing %q in output:\n%s", want, out1)
		}
	}
	if strings.Contains(out1, "上一周期最终结单") {
		t.Errorf("case 1 must not attach previous cycle summary before Toronto reset:\n%s", out1)
	}

	// Case 2: 2026-12-23 08:00 CST (Toronto 2026-12-22 19:00 EST) -> new cycle 12-22 ~ 01-21,
	// triggers previous cycle closing summary, current cycle = 103.00 GiB, today Dec 23 = 48.00 GiB,
	// yesterday Dec 22 = 107.00 GiB, and 4 continuous trend days without truncation.
	nowUTCFunc = func() time.Time { return time.Date(2026, time.December, 23, 0, 0, 0, 0, time.UTC) }
	stdout.Reset()
	stderr.Reset()
	rc = Run([]string{"--env", envFile, "--dry-run"}, &stdout, &stderr)
	if rc != 0 {
		t.Fatalf("case 2 rc = %d, stderr=%s", rc, stderr.String())
	}
	out2 := stdout.String()
	for _, want := range []string{
		"计费周期: 2026-12-22 ~ 2027-01-21",
		"统计截止: 2026-12-23",
		"第 1/31 天",
		"计费流量: 103.00 GiB",
		"单日统计 (2026-12-23)",
		"计费流量: 48.00 GiB",
		"上一周期最终结单",
		"计费周期: 2026-11-22 ~ 2026-12-21",
		"计费流量: 102.00 GiB",
		"12-23",
		"12-22",
		"107.00 GiB",
		"12-21",
		"72.00 GiB",
		"12-20",
		"48.00 GiB",
		"生成时间: 2026-12-23 08:00:00 CST",
	} {
		if !strings.Contains(out2, want) {
			t.Errorf("case 2 missing %q in output:\n%s", want, out2)
		}
	}
}

func TestBuildTelegramBotHandlerActions(t *testing.T) {
	origFetch := fetchRawInterfacesFunc
	origNow := nowUTCFunc
	t.Cleanup(func() {
		fetchRawInterfacesFunc = origFetch
		nowUTCFunc = origNow
	})

	now := time.Date(2026, time.December, 16, 10, 0, 0, 0, time.UTC)
	nowUTCFunc = func() time.Time { return now }

	var entries []vnstat.HourEntry
	start := now.Add(-24 * time.Hour)
	for ts := start; ts.Before(now); ts = ts.Add(5 * time.Minute) {
		y, m, d := ts.Year(), int(ts.Month()), ts.Day()
		hr, mn := ts.Hour(), ts.Minute()
		entries = append(entries, vnstat.HourEntry{
			Date: &vnstat.DatePayload{Year: &y, Month: &m, Day: &d},
			Time: &vnstat.TimePayload{Hour: &hr, Minute: &mn},
			Rx:   100 * 1024 * 1024,
			Tx:   50 * 1024 * 1024,
		})
	}
	fetchRawInterfacesFunc = func(_ string, _ []string) (map[string]vnstat.Payload, error) {
		return map[string]vnstat.Payload{
			"eth0": {
				JSONVersion: "2",
				Interfaces: []vnstat.InterfacePayload{
					{
						Name: "eth0",
						Traffic: &vnstat.TrafficPayload{
							FiveMinute: entries,
							Day: []vnstat.DayEntry{
								{Date: &vnstat.DatePayload{Year: intPtr(2026), Month: intPtr(11), Day: intPtr(15)}, Rx: 20 * gib, Tx: 10 * gib},
								{Date: &vnstat.DatePayload{Year: intPtr(2026), Month: intPtr(12), Day: intPtr(15)}, Rx: 5 * gib, Tx: 2 * gib},
								{Date: &vnstat.DatePayload{Year: intPtr(2026), Month: intPtr(12), Day: intPtr(16)}, Rx: 3 * gib, Tx: 1 * gib},
							},
						},
					},
				},
			},
		}, nil
	}

	tmpDir := t.TempDir()
	stateFile := filepath.Join(tmpDir, "state.json")
	envFile := filepath.Join(tmpDir, ".env")
	content := strings.Join([]string{
		"SERVER_NAME=tg-box",
		"TRAFFIC_INTERFACE=eth0",
		"RESET_DAY=1",
		"RESET_TIMEZONE=UTC",
		"VNSTAT_TIMEZONE=UTC",
		"REPORT_MODE=yesterday",
		"MONTHLY_LIMIT=200",
		"REPORT_LANG=zh",
		"ANOMALY_STATE_FILE=" + stateFile,
	}, "\n") + "\n"
	if err := os.WriteFile(envFile, []byte(content), 0o600); err != nil {
		t.Fatalf("write env: %v", err)
	}
	for _, k := range []string{
		"SERVER_NAME", "TRAFFIC_INTERFACE", "RESET_DAY", "RESET_TIMEZONE", "REPORT_TIMEZONE",
		"VNSTAT_TIMEZONE", "REPORT_MODE", "MONTHLY_LIMIT", "REPORT_LANG", "ANOMALY_STATE_FILE",
	} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}

	cfg, err := config.Load(envFile, false)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	store := anomaly.NewStateStore(stateFile)
	handler := buildTelegramBotHandler(cfg, "zh", nil, false, store)
	ctx := context.Background()

	// /report uses configured REPORT_MODE=yesterday -> 2026-12-15
	resReport, err := handler(ctx, notifier.BotActionReport)
	if err != nil {
		t.Fatalf("BotActionReport: %v", err)
	}
	if !strings.Contains(resReport.HTML, "2026-12-15") || resReport.ReplyMarkup == nil {
		t.Errorf("BotActionReport unexpected output:\n%s", resReport.HTML)
	}

	// /today switches to today -> 2026-12-16
	resToday, err := handler(ctx, notifier.BotActionToday)
	if err != nil {
		t.Fatalf("BotActionToday: %v", err)
	}
	if !strings.Contains(resToday.HTML, "2026-12-16") || !strings.Contains(resToday.HTML, "更新时间:") {
		t.Errorf("BotActionToday unexpected output:\n%s", resToday.HTML)
	}

	// /prev shows previous cycle -> 2026-11-01 ~ 2026-11-30
	resPrev, err := handler(ctx, notifier.BotActionPrevCycle)
	if err != nil {
		t.Fatalf("BotActionPrevCycle: %v", err)
	}
	if !strings.Contains(resPrev.HTML, "2026-11-01 ~ 2026-11-30") {
		t.Errorf("BotActionPrevCycle unexpected output:\n%s", resPrev.HTML)
	}

	// /anomaly runs read-only diagnostic without creating/mutating state file
	resAnomaly, err := handler(ctx, notifier.BotActionAnomaly)
	if err != nil {
		t.Fatalf("BotActionAnomaly: %v", err)
	}
	if !strings.Contains(resAnomaly.HTML, "异常流量检测诊断") || resAnomaly.ReplyMarkup == nil {
		t.Errorf("BotActionAnomaly unexpected output:\n%s", resAnomaly.HTML)
	}
	if _, err := os.Stat(stateFile); !os.IsNotExist(err) {
		t.Errorf("BotActionAnomaly must not mutate anomaly state file")
	}

	// /help renders interactive menu guide
	resHelp, err := handler(ctx, notifier.BotActionHelp)
	if err != nil {
		t.Fatalf("BotActionHelp: %v", err)
	}
	if !strings.Contains(resHelp.HTML, "/report") || !strings.Contains(resHelp.HTML, "/anomaly") {
		t.Errorf("BotActionHelp unexpected output:\n%s", resHelp.HTML)
	}
}
