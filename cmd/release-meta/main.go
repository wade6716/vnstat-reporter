package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/wade6716/vnstat-reporter/internal/release"
	"github.com/wade6716/vnstat-reporter/internal/version"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "Usage: release-meta <version|notes|check> [options]")
		return 1
	}

	subcmd := args[0]
	ver := version.Version

	switch subcmd {
	case "version":
		fmt.Println(ver)
		return 0

	case "notes":
		fs := flag.NewFlagSet("notes", flag.ContinueOnError)
		targetVer := fs.String("version", ver, "Target version (defaults to current version).")
		outputPath := fs.String("output", "", "Write extracted notes to a file.")
		changelogPath := fs.String("changelog", "CHANGELOG.md", "Path to CHANGELOG.md.")
		if err := fs.Parse(args[1:]); err != nil {
			return 1
		}
		notes, err := release.ExtractReleaseNotes(*targetVer, *changelogPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			return 1
		}
		if *outputPath != "" {
			if err := os.WriteFile(*outputPath, []byte(notes+"\n"), 0o644); err != nil {
				fmt.Fprintf(os.Stderr, "Error: %v\n", err)
				return 1
			}
		} else {
			fmt.Println(notes)
		}
		return 0

	case "check":
		fs := flag.NewFlagSet("check", flag.ContinueOnError)
		tag := fs.String("tag", "", "Optional git tag (e.g. v2.0.0) to verify against current version.")
		changelogPath := fs.String("changelog", "CHANGELOG.md", "Path to CHANGELOG.md.")
		if err := fs.Parse(args[1:]); err != nil {
			return 1
		}
		if err := release.Check(ver, *changelogPath, *tag); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			return 1
		}
		fmt.Printf("OK: version=%s, CHANGELOG.md entry verified.\n", ver)
		return 0

	default:
		fmt.Fprintf(os.Stderr, "Unknown command: %q (expected version, notes, or check)\n", subcmd)
		return 1
	}
}
