// Package dotenv provides a lightweight .env file loader compatible with python-dotenv semantics.
package dotenv

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"
)

// Entry represents a single key-value pair parsed from a .env file.
type Entry struct {
	Key   string
	Value string
}

// Parse reads key-value pairs from a .env formatted reader.
func Parse(r io.Reader) ([]Entry, error) {
	var entries []Entry
	scanner := bufio.NewScanner(r)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := scanner.Text()
		if lineNo == 1 {
			line = strings.TrimPrefix(line, "\uFEFF")
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}

		// Support optional leading `export `
		if strings.HasPrefix(trimmed, "export ") || strings.HasPrefix(trimmed, "export\t") {
			trimmed = strings.TrimSpace(trimmed[len("export"):])
		}

		eqIdx := strings.IndexByte(trimmed, '=')
		if eqIdx <= 0 {
			continue
		}

		key := strings.TrimSpace(trimmed[:eqIdx])
		if key == "" {
			continue
		}
		rawVal := strings.TrimLeft(trimmed[eqIdx+1:], " \t")
		val, err := parseValue(rawVal)
		if err != nil {
			return nil, fmt.Errorf("line %d (%s): %w", lineNo, key, err)
		}
		entries = append(entries, Entry{Key: key, Value: val})
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return entries, nil
}

func parseValue(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}

	switch raw[0] {
	case '"':
		return parseDoubleQuoted(raw[1:])
	case '\'':
		return parseSingleQuoted(raw[1:])
	default:
		return parseUnquoted(raw), nil
	}
}

func parseDoubleQuoted(s string) (string, error) {
	var b strings.Builder
	escaped := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if escaped {
			switch ch {
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			case '"':
				b.WriteByte('"')
			case '\\':
				b.WriteByte('\\')
			case '$':
				b.WriteByte('$')
			default:
				b.WriteByte('\\')
				b.WriteByte(ch)
			}
			escaped = false
			continue
		}
		if ch == '\\' {
			escaped = true
			continue
		}
		if ch == '"' {
			return b.String(), nil
		}
		b.WriteByte(ch)
	}
	return "", fmt.Errorf("unterminated double-quoted value")
}

func parseSingleQuoted(s string) (string, error) {
	idx := strings.IndexByte(s, '\'')
	if idx < 0 {
		return "", fmt.Errorf("unterminated single-quoted value")
	}
	return s[:idx], nil
}

func parseUnquoted(s string) string {
	// Strip inline comments only when '#' is preceded by whitespace
	// so passwords/tokens containing '#' remain intact.
	for i := 0; i < len(s); i++ {
		if s[i] == '#' && i > 0 && (s[i-1] == ' ' || s[i-1] == '\t') {
			return strings.TrimRight(s[:i], " \t")
		}
	}
	return strings.TrimRight(s, " \t")
}

// Load reads a .env file and sets process environment variables.
// When override is false, existing environment variables are preserved.
func Load(path string, override bool) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	entries, err := Parse(f)
	if err != nil {
		return err
	}

	// Track keys already set in the environment prior to this file load
	// so duplicate keys within the same file still follow last-wins semantics.
	preExisting := make(map[string]bool)
	if !override {
		for _, e := range entries {
			if _, exists := os.LookupEnv(e.Key); exists {
				preExisting[e.Key] = true
			}
		}
	}

	for _, e := range entries {
		if !override && preExisting[e.Key] {
			continue
		}
		if err := os.Setenv(e.Key, e.Value); err != nil {
			return err
		}
	}
	return nil
}
