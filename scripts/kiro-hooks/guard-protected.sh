#!/usr/bin/env bash
# Kiro PreToolUse hook (matcher: "write"). Blocks agent writes to human-owned verification inputs
# (AGENTS.md rule 7, design doc §33.8). Kiro sends the tool call as JSON on stdin; a non-zero exit
# blocks the tool and sends stderr to the agent (kiro.dev/docs/hooks/actions).
#
# The exact field name for the target path differs between write tools, so this checks the whole
# payload: any mention of a protected path in a write call is blocked (fail safe).
set -uo pipefail

# Normalize Windows separators: every run of backslashes (JSON-escaped or not) becomes "/".
payload="$(tr '\\' '/' | tr -s '/')"

protected=(
  "demo/protected-tests/"
  "demo/holdouts/"
  "contracts/business/"
  "tests/golden/"
  "demo/services/"
)

for p in "${protected[@]}"; do
  if grep -qF -- "$p" <<<"$payload"; then
    echo "BLOCKED by .kiro/hooks/protected-guard.json: '$p' is human-owned (protected tests, holdouts, business contracts, golden expectations, service allowlists). Changing it needs the user's explicit approval and a DEC entry in SYSTEMS.md (AGENTS.md rule 7)." >&2
    exit 2
  fi
done
exit 0
