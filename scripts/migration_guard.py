#!/usr/bin/env python3
"""Fail when a change edits, renames or deletes a goose migration that is on the base branch,
or adds migrations that do not continue the numbering without gaps.

Usage: migration_guard.py BASE_REF   (e.g. origin/main)
"""
from __future__ import annotations

import re
import subprocess
import sys

DIR = "migrations_pg/"
LEGACY_DIR = "App/migrations_pg/"


def git(*args: str) -> str:
    return subprocess.run(["git", *args], capture_output=True, text=True, check=True).stdout


def main() -> int:
    base = sys.argv[1]
    errors = []

    base_dir = DIR if git("ls-tree", "--name-only", base, DIR).strip() else LEGACY_DIR
    numbers = lambda text: sorted(int(m) for m in re.findall(r"(?:^|/)(\d{5})_[^/\s]*\.sql$", text, flags=re.M))
    before = numbers(git("ls-tree", "--name-only", base, base_dir))
    after = numbers(git("ls-tree", "--name-only", "HEAD", DIR))

    if base_dir == DIR:
        for line in git("diff", "--name-status", f"{base}...HEAD", "--", DIR).splitlines():
            status, *paths = line.split("\t")
            if status[0] != "A":
                errors.append(f"{status} {' '.join(paths)}: a migration on {base} must never change; add a new file")
    else:
        # One-time relocation from App/migrations_pg/ -> migrations_pg/: verify every base migration is preserved byte-for-byte.
        for name in git("ls-tree", "--name-only", base, LEGACY_DIR).splitlines():
            rel = name.removeprefix(LEGACY_DIR)
            old_blob = git("rev-parse", f"{base}:{LEGACY_DIR}{rel}").strip()
            new_blob = git("rev-parse", f"HEAD:{DIR}{rel}").strip()
            if old_blob != new_blob:
                errors.append(f"{DIR}{rel}: relocated migration differs from {base}:{LEGACY_DIR}{rel}")

    added = [n for n in after if n not in before]
    expected = list(range((before[-1] if before else 0) + 1, (before[-1] if before else 0) + 1 + len(added)))
    if added != expected:
        errors.append(f"new migrations {added} must be numbered {expected} (no gaps, no reuse)")
    for error in errors:
        print(f"::error title=Migration guard::{error}")
    print("migration guard: OK" if not errors else f"migration guard: {len(errors)} problem(s)")
    return 1 if errors else 0


if __name__ == "__main__":
    raise SystemExit(main())
