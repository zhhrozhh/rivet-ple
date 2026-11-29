"""Check the preparation handoff against the declared input roots."""
import json
import os
from pathlib import Path
import sys


def check(directory):
    if not (directory / "brief.md").read_text().strip():
        yield "brief.md is empty"
    index = json.loads((directory / "sources.json").read_text())
    if not isinstance(index.get("scope"), str) or not index["scope"].strip():
        yield "document the search scope, including app-only tasks"
    roots, rows = index["roots"], index["files"]
    if not isinstance(roots, list) or not isinstance(rows, list):
        yield "roots and files must be arrays"
        return
    seen = set()
    for i, row in enumerate(rows):
        fields = ("path", "status", "summary", "importance", "reason", "use", "evidence")
        if not isinstance(row, dict) or not all(isinstance(row.get(k), str) and row[k].strip() for k in fields):
            yield f"row {i + 1} lacks required fields"
            continue
        path = row["path"]
        if path in seen:
            yield f"duplicate record: {path}"
        seen.add(path)
        if row["status"] not in ("inspected", "unreadable", "excluded") or row["importance"] not in ("high", "medium", "low", "unknown"):
            yield f"invalid assessment: {path}"
        if path.startswith("/") and not Path(path.split("!", 1)[0]).is_file():
            yield f"file does not exist: {path}"
    for name in roots:
        root = Path(name)
        if not root.is_absolute() or not root.exists():
            yield f"missing or relative root: {root}"
            continue
        if root == Path("/") or root == directory or root in directory.parents:
            yield f"use specific input roots: {root}"
            continue
        if root.is_file():
            if str(root) not in seen:
                yield f"missing file: {root}"
            continue
        def fail(error):
            raise error
        for base, _, files in os.walk(root, onerror=fail):
            for filename in files:
                path = Path(base) / filename
                if path.is_file() and str(path) not in seen:
                    yield f"missing file: {path}"


if __name__ == "__main__":
    from itertools import islice
    try:
        issues = list(islice(check(Path(sys.argv[1])), 40))
    except (OSError, ValueError, KeyError, TypeError) as exc:
        issues = [f"unusable intake: {exc}"]
    print("\n".join(issues) or "OK")
