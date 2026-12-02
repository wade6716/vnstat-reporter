package dotenv

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	input := "\uFEFF" + `
# Leading comment
SERVER_NAME=edge-01
export TRAFFIC_INTERFACE=eth0,wg0
SMTP_PASS=p@ss#word123 # trailing inline comment
QUOTED_DOUBLE="hello \"world\"\nline2" # trailing comment
QUOTED_SINGLE='literal\nvalue#notcomment' # trailing comment
EMPTY_VAL=
SPACED =  value with spaces  
DUP_KEY=first
DUP_KEY=second
`
	entries, err := Parse(strings.NewReader(input))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	got := make(map[string]string)
	for _, e := range entries {
		got[e.Key] = e.Value
	}

	want := map[string]string{
		"SERVER_NAME":       "edge-01",
		"TRAFFIC_INTERFACE": "eth0,wg0",
		"SMTP_PASS":         "p@ss#word123",
		"QUOTED_DOUBLE":     "hello \"world\"\nline2",
		"QUOTED_SINGLE":     `literal\nvalue#notcomment`,
		"EMPTY_VAL":         "",
		"SPACED":            "value with spaces",
		"DUP_KEY":           "second",
	}

	for k, w := range want {
		if got[k] != w {
			t.Errorf("key %q: got %q, want %q", k, got[k], w)
		}
	}
}

func TestLoadOverrideBehavior(t *testing.T) {
	tmpDir := t.TempDir()
	envPath := filepath.Join(tmpDir, ".env")
	content := "DOTENV_TEST_A=from_file\nDOTENV_TEST_B=from_file\n"
	if err := os.WriteFile(envPath, []byte(content), 0o600); err != nil {
		t.Fatalf("write env: %v", err)
	}

	t.Setenv("DOTENV_TEST_A", "from_env")
	os.Unsetenv("DOTENV_TEST_B")
	t.Cleanup(func() { os.Unsetenv("DOTENV_TEST_B") })

	if err := Load(envPath, false); err != nil {
		t.Fatalf("Load(override=false) failed: %v", err)
	}
	if got := os.Getenv("DOTENV_TEST_A"); got != "from_env" {
		t.Errorf("override=false modified existing env: got %q, want from_env", got)
	}
	if got := os.Getenv("DOTENV_TEST_B"); got != "from_file" {
		t.Errorf("override=false did not set missing env: got %q, want from_file", got)
	}

	if err := Load(envPath, true); err != nil {
		t.Fatalf("Load(override=true) failed: %v", err)
	}
	if got := os.Getenv("DOTENV_TEST_A"); got != "from_file" {
		t.Errorf("override=true did not override existing env: got %q, want from_file", got)
	}
}
