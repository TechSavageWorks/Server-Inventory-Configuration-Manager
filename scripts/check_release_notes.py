#!/usr/bin/env python3
"""Fail when a release's first three note bullets hold Markdown.

The update feed and the in-app update banner show the first three "- "
bullets of docs/release-notes/<version>.md verbatim as plain text (AGENTS.md,
Release and handoff), so **bold**, `code` or [links](url) there show their
marks. Notes from 3.4.8 on are checked; older ones are already published.

It also fails when appVersion, collectorVersion and the collector's
$scriptVersion disagree, or when the version has no notes file. A pull
request that changes only the version and its notes reuses the Windows pass
of the tree it came from (rule 439), so this check runs on every pull request
in place of the Windows Test-Source version check.
"""
import pathlib
import re
import sys

ROOT = pathlib.Path(__file__).resolve().parent.parent
FIRST_CHECKED = (3, 4, 8)
MARKUP = re.compile(r"\*\*|__|`|\[[^\]]*\]\([^)]*\)|(^|\s)[*_][^\s*_]")


def version_of(path):
    match = re.fullmatch(r"(\d+)\.(\d+)\.(\d+)(?:-test\.\d+)?", path.stem)
    return tuple(int(part) for part in match.groups()) if match else None


def version_problems():
    main = (ROOT / "src" / "app" / "main.go").read_text(encoding="utf-8")
    collector = (ROOT / "src" / "app" / "Export-ServerInventory.ps1").read_text(encoding="utf-8-sig")
    app = re.search(r'^\s*appVersion\s*=\s*"(\d+\.\d+\.\d+)(?:-test\.[1-9]\d*)?"', main, re.M)
    col = re.search(r'^\s*collectorVersion\s*=\s*"(\d+\.\d+\.\d+)"', main, re.M)
    script = re.search(r"^\$scriptVersion = '(\d+\.\d+\.\d+)'", collector, re.M)
    if not (app and col and script):
        return ["src/app/main.go or the collector: version line not found"]
    if not app.group(1) == col.group(1) == script.group(1):
        return [f"Version mismatch: appVersion {app.group(1)}, collectorVersion {col.group(1)}, $scriptVersion {script.group(1)}"]
    notes = ROOT / "docs" / "release-notes" / f"{app.group(1)}.md"
    if not notes.is_file():
        return [f"{notes.relative_to(ROOT)} is missing for version {app.group(1)}"]
    return []


def problems():
    found = version_problems()
    for path in sorted((ROOT / "docs" / "release-notes").glob("*.md")):
        version = version_of(path)
        if version is None or version < FIRST_CHECKED:
            continue
        bullets = [line for line in path.read_text(encoding="utf-8").splitlines() if re.match(r"^\s*-\s+", line)]
        for line in bullets[:3]:
            text = re.sub(r"^\s*-\s+", "", line).strip()
            if MARKUP.search(text):
                found.append(f"{path.relative_to(ROOT)}: Markdown in an update-banner bullet: {text[:80]}")
    return found


if __name__ == "__main__":
    issues = problems()
    for issue in issues:
        print(issue)
    sys.exit(1 if issues else 0)
