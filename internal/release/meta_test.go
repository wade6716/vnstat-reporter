package release

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wade6716/vnstat-reporter/internal/version"
)

func TestRepoVersionAndChangelogAreValid(t *testing.T) {
	changelogPath := filepath.Join("..", "..", "CHANGELOG.md")
	ver := version.Version

	if err := ValidateSemver(ver); err != nil {
		t.Fatalf("ValidateSemver(%q): %v", ver, err)
	}
	notes, err := ExtractReleaseNotes(ver, changelogPath)
	if err != nil {
		t.Fatalf("ExtractReleaseNotes(%q): %v", ver, err)
	}
	if !strings.Contains(notes, "### ") {
		t.Errorf("expected markdown subheading in release notes, got:\n%s", notes)
	}
	if err := Check(ver, changelogPath, "v"+ver); err != nil {
		t.Fatalf("Check failed: %v", err)
	}
}

func TestMissingChangelogEntryFails(t *testing.T) {
	tmp := t.TempDir()
	cl := filepath.Join(tmp, "CHANGELOG.md")
	if err := os.WriteFile(cl, []byte("# Changelog\n\n## [Unreleased]\n"), 0o600); err != nil {
		t.Fatalf("write changelog: %v", err)
	}
	if _, err := ExtractReleaseNotes("9.9.9", cl); err == nil {
		t.Fatalf("expected error for missing version section")
	}
}

func TestTagMismatchFails(t *testing.T) {
	changelogPath := filepath.Join("..", "..", "CHANGELOG.md")
	if err := Check(version.Version, changelogPath, "v0.0.0"); err == nil {
		t.Fatalf("expected error for mismatched tag")
	}
}
