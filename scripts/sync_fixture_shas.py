"""Sync demo commit SHAs into the frontend fixtures after the demo history is rebuilt.

The demo history SHAs change whenever demo code or the vendored SDK changes (DEC-009). The UI
fixtures quote those SHAs, so this script rewrites them from var/repos/payment-service.commits.json:

    uv run --no-project python -I scripts/sync_fixture_shas.py

It replaces the C1/C2/C3 constants in frontend/src/fixtures/incidents.ts, then every 7-character
short form of the old SHAs in the fixtures and their tests.
"""

from __future__ import annotations

import json
import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
COMMITS = ROOT / "var" / "repos" / "payment-service.commits.json"
INCIDENTS = ROOT / "frontend" / "src" / "fixtures" / "incidents.ts"
FILES = [
    INCIDENTS,
    ROOT / "frontend" / "src" / "fixtures" / "timeline.ts",
    ROOT / "frontend" / "src" / "features" / "timeline" / "TimelinePage.test.tsx",
]


def main() -> None:
    commits = json.loads(COMMITS.read_text(encoding="utf-8"))
    new = {k: commits[f"c{k[1]}"]["sha"] for k in ("C1", "C2", "C3")}

    text = INCIDENTS.read_text(encoding="utf-8")
    old = {}
    for name in new:
        m = re.search(rf"export const {name} = '([0-9a-f]{{40}})'", text)
        if not m:
            sys.exit(f"{name} constant not found in {INCIDENTS}")
        old[name] = m.group(1)

    changed = 0
    for path in FILES:
        s = path.read_text(encoding="utf-8")
        before = s
        for name in new:
            s = s.replace(old[name], new[name]).replace(old[name][:7], new[name][:7])
        if s != before:
            path.write_text(s, encoding="utf-8", newline="\n")
            changed += 1
    for name in new:
        print(f"{name}: {old[name][:7]} -> {new[name][:7]}")
    print(f"updated {changed} file(s)")


if __name__ == "__main__":
    main()
