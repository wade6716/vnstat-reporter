// Package release validates project semantic versioning and extracts release notes from CHANGELOG.md.
package release

import (
	"fmt"
	"os"
	"regexp"
	"strings"
)

var (
	semverRe = regexp.MustCompile(
		`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)` +
			`(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?` +
			`(?:\+([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?$`,
	)
	headingRe = regexp.MustCompile(`^##\s+\[([^\]]+)\](?:\s*-\s*(.+))?\s*$`)
	linkRefRe = regexp.MustCompile(`^\[[^\]]+\]:\s+https?://`)
)

// ValidateSemver checks that version adheres to Semantic Versioning 2.0.0.
func ValidateSemver(ver string) error {
	if !semverRe.MatchString(ver) {
		return fmt.Errorf("version %q is not valid Semantic Versioning (e.g. 1.0.0 or 1.2.0-rc.1)", ver)
	}
	return nil
}

// ExtractReleaseNotes extracts the Markdown body for `## [<ver>]` from changelogPath.
func ExtractReleaseNotes(ver string, changelogPath string) (string, error) {
	raw, err := os.ReadFile(changelogPath)
	if err != nil {
		return "", err
	}

	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	collecting := false
	var collected []string

	for _, line := range lines {
		if m := headingRe.FindStringSubmatch(line); m != nil {
			headingVer := strings.TrimSpace(m[1])
			if collecting {
				break
			}
			if headingVer == ver {
				collecting = true
				continue
			}
		} else if collecting {
			if linkRefRe.MatchString(line) {
				break
			}
			collected = append(collected, line)
		}
	}

	if !collecting {
		return "", fmt.Errorf("version section '## [%s]' not found in %s", ver, changelogPath)
	}

	body := strings.TrimSpace(strings.Join(collected, "\n"))
	if body == "" {
		return "", fmt.Errorf("version section '## [%s]' in %s is empty", ver, changelogPath)
	}
	return body, nil
}

// Check validates semver, verifies the matching CHANGELOG.md entry, and checks optional git tag.
func Check(ver string, changelogPath string, tag string) error {
	if err := ValidateSemver(ver); err != nil {
		return err
	}
	if _, err := ExtractReleaseNotes(ver, changelogPath); err != nil {
		return err
	}
	if tag != "" {
		expected := "v" + ver
		if tag != expected {
			return fmt.Errorf("git tag %q does not match expected %q", tag, expected)
		}
	}
	return nil
}
