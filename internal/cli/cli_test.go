package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	if !strings.Contains(stderr.String(), "vnstat-reporter") {
		t.Errorf("--help stderr did not contain usage text: %q", stderr.String())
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
