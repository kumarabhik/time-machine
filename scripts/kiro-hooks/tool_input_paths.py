"""Print the single-line string values of a Kiro PreToolUse payload's tool_input, one per line.

Used by guard-protected.sh (Kiro RQ-11, DEC-035). The name of the field holding the target path
of Kiro's write tools is not documented, so every single-line string is printed, whatever its
key and nesting: a target path is always one line, while file content (where a protected path
may appear in a comment) usually spans several. Exit 3 if the payload is not a JSON object, so
the caller falls back to checking the whole payload.
"""

import json
import sys


def strings(value: object) -> list[str]:
    if isinstance(value, str):
        return [value]
    if isinstance(value, dict):
        return [s for v in value.values() for s in strings(v)]
    if isinstance(value, list):
        return [s for v in value for s in strings(v)]
    return []


def main() -> int:
    try:
        doc = json.loads(sys.stdin.read())
    except (ValueError, UnicodeDecodeError):
        return 3
    if not isinstance(doc, dict):
        return 3
    target = doc.get("tool_input", doc)
    for s in strings(target):
        if "\n" not in s and "\r" not in s:
            sys.stdout.write(s + "\n")
    return 0


if __name__ == "__main__":
    sys.exit(main())
