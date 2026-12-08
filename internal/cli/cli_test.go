package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	_ "time/tzdata"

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
		"SERVER_NAME", "TRAFFIC_INTERFACE", "RESET_DAY", "RESET_TIMEZONE",
		"VNSTAT_TIMEZONE", "MONTHLY_LIMIT", "REPORT_LANG", "REPORT_MODE",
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
		"SERVER_NAME", "TRAFFIC_INTERFACE", "RESET_DAY", "RESET_TIMEZONE", "VNSTAT_TIMEZONE",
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
