#!/usr/bin/env bash
# Kiro PreToolUse hook (matcher: "write"). Blocks agent writes to human-owned verification inputs
# (AGENTS.md rule 7, design doc §33.8). Kiro sends the tool call as JSON on stdin; a non-zero exit
# blocks the tool and sends stderr to the agent (kiro.dev/docs/hooks/actions).
#
# Kiro's docs don't name the field that holds a write tool's target path, so this checks every
# single-line string value in tool_input, whatever its key (DEC-035, Kiro RQ-11). A protected path
# that appears only inside multi-line file content (a code comment, a test string) is not a write
# to it and is allowed. If the payload can't be parsed, the whole payload is checked (fail safe).
# Tests: bash tests/security/guard_protected_test.sh
set -uo pipefail

raw="$(cat)"
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
py=""
for candidate in python3 python; do
  if command -v "$candidate" >/dev/null 2>&1 && "$candidate" -c "" >/dev/null 2>&1; then py="$candidate"; break; fi
done

checked=""
if [[ -n "$py" ]]; then
  if values="$(printf '%s' "$raw" | "$py" -I "$here/tool_input_paths.py")"; then
    checked="$values"
  else
    checked="$raw"
  fi
else
  checked="$raw"
fi

# Normalize Windows separators: every run of backslashes (JSON-escaped or not) becomes "/".
checked="$(printf '%s' "$checked" | tr '\\' '/' | tr -s '/')"

protected=(
  "demo/protected-tests/"
  "demo/holdouts/"
  "contracts/business/"
  "tests/golden/"
  "demo/services/"
)

for p in "${protected[@]}"; do
  if grep -qF -- "$p" <<<"$checked"; then
    echo "BLOCKED by .kiro/hooks/protected-guard.json: '$p' is human-owned (protected tests, holdouts, business contracts, golden expectations, service allowlists). Changing it needs the user's explicit approval and a DEC entry in SYSTEMS.md (AGENTS.md rule 7)." >&2
    exit 2
  fi
done
exit 0
