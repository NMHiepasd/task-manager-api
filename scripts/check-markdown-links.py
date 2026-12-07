#!/usr/bin/env python3
"""Verify that relative local Markdown links resolve to existing files in the repository."""

from __future__ import annotations

import pathlib
import re
import sys

ROOT = pathlib.Path(__file__).resolve().parent.parent
EXCLUDE_DIRS = {".git", ".agents", "node_modules", "vendor", "docs/archive"}
LINK_RE = re.compile(r"!?\[[^\]]*\]\(([^)]+)\)")


def is_excluded(path: pathlib.Path) -> bool:
    rel = path.relative_to(ROOT).as_posix()
    return any(rel == d or rel.startswith(d + "/") for d in EXCLUDE_DIRS)


def check_file(md_path: pathlib.Path) -> list[str]:
    errors: list[str] = []
    in_fence = False
    for line_no, raw_line in enumerate(md_path.read_text(encoding="utf-8").splitlines(), start=1):
        stripped = raw_line.strip()
        if stripped.startswith("```") or stripped.startswith("~~~"):
            in_fence = not in_fence
            continue
        if in_fence:
            continue

        for match in LINK_RE.finditer(raw_line):
            target = match.group(1).strip().split()[0].strip("<>")
            if not target or target.startswith(("#", "http://", "https://", "mailto:")):
                continue
            path_part = target.split("#", 1)[0]
            if not path_part:
                continue
            if path_part.startswith("/"):
                resolved = ROOT / path_part.lstrip("/")
            else:
                resolved = (md_path.parent / path_part).resolve()
            if not resolved.exists():
                rel_md = md_path.relative_to(ROOT).as_posix()
                errors.append(f"{rel_md}:{line_no}: broken link -> {target}")
    return errors


def main() -> int:
    warn_only = "--warn-only" in sys.argv[1:]
    all_errors: list[str] = []
    for md_file in sorted(ROOT.rglob("*.md")):
        if is_excluded(md_file):
            continue
        all_errors.extend(check_file(md_file))

    if all_errors:
        print("\n".join(all_errors), file=sys.stderr)
        print(f"Found {len(all_errors)} broken local Markdown link(s).", file=sys.stderr)
        return 0 if warn_only else 1

    print("Markdown local link check passed with 0 broken links.")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
