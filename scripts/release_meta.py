#!/usr/bin/env python3
"""Read and validate project version and release notes for CI/CD."""

from __future__ import annotations

import argparse
import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
INIT_FILE = ROOT / "vnstat_reporter" / "__init__.py"
CHANGELOG_FILE = ROOT / "CHANGELOG.md"

VERSION_RE = re.compile(r'^__version__\s*=\s*["\']([^"\']+)["\']', re.MULTILINE)
SEMVER_RE = re.compile(
    r"^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)"
    r"(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?"
    r"(?:\+([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?$"
)
HEADING_RE = re.compile(r"^##\s+\[([^\]]+)\](?:\s*-\s*(.+))?\s*$")


def read_version(init_file: Path = INIT_FILE) -> str:
    content = init_file.read_text(encoding="utf-8")
    match = VERSION_RE.search(content)
    if not match:
        raise ValueError(f"Could not find __version__ in {init_file}")
    return match.group(1).strip()


def validate_semver(version: str) -> None:
    if not SEMVER_RE.match(version):
        raise ValueError(f"Version {version!r} is not valid Semantic Versioning (e.g. 1.0.0 or 1.2.0-rc.1).")


def extract_release_notes(version: str, changelog_file: Path = CHANGELOG_FILE) -> str:
    """Extract the Markdown body for `## [<version>]` from CHANGELOG.md."""
    lines = changelog_file.read_text(encoding="utf-8").splitlines()
    collecting = False
    collected: list[str] = []

    for line in lines:
        match = HEADING_RE.match(line)
        if match:
            heading_ver = match.group(1).strip()
            if collecting:
                break
            if heading_ver == version:
                collecting = True
                continue
        elif collecting:
            # Stop before link reference definitions at the bottom of CHANGELOG.md
            if re.match(r"^\[[^\]]+\]:\s+https?://", line):
                break
            collected.append(line)

    if not collecting:
        raise ValueError(f"Version section '## [{version}]' not found in {changelog_file}")

    body = "\n".join(collected).strip()
    if not body:
        raise ValueError(f"Version section '## [{version}]' in {changelog_file} is empty.")
    return body


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Extract and validate release metadata from repository files.")
    subparsers = parser.add_subparsers(dest="command", required=True)

    subparsers.add_parser("version", help="Print the current version from vnstat_reporter/__init__.py.")

    notes_p = subparsers.add_parser("notes", help="Extract release notes for a version from CHANGELOG.md.")
    notes_p.add_argument("--version", default=None, help="Target version (defaults to current __version__).")
    notes_p.add_argument("--output", type=Path, default=None, help="Write extracted notes to a file.")

    check_p = subparsers.add_parser("check", help="Validate __version__, CHANGELOG.md entry, and optional git tag.")
    check_p.add_argument("--tag", default=None, help="Optional git tag (e.g. v1.0.0) to verify against __version__.")

    args = parser.parse_args(argv)

    try:
        version = read_version()
        if args.command == "version":
            print(version)
            return 0

        if args.command == "notes":
            target_ver = args.version or version
            notes = extract_release_notes(target_ver)
            if args.output is not None:
                args.output.write_text(notes + "\n", encoding="utf-8")
            else:
                print(notes)
            return 0

        if args.command == "check":
            validate_semver(version)
            extract_release_notes(version)
            if args.tag:
                expected_tag = f"v{version}"
                if args.tag != expected_tag:
                    raise ValueError(f"Git tag {args.tag!r} does not match expected {expected_tag!r}.")
            print(f"OK: version={version}, CHANGELOG.md entry verified.")
            return 0
    except ValueError as exc:
        print(f"Error: {exc}", file=sys.stderr)
        return 1

    return 1


if __name__ == "__main__":
    sys.exit(main())
