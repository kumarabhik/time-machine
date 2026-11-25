#!/usr/bin/env bash
# Kiro PostToolUse hook (matcher: "write"). Runs the fast checks for whichever component the agent
# just wrote to (design doc §30.2). On failure it exits non-zero so Kiro feeds stderr back to the
# agent. Database-backed tests skip themselves unless TM_TEST_DATABASE_URL is set.
set -uo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
payload="$(cat)"
touched() { grep -qE -- "$1" <<<"$payload"; }

fail=0
run() {
  local label="$1"; shift
  if out="$("$@" 2>&1)"; then
    echo "ok   $label"
  else
    echo "FAIL $label" >&2
    echo "$out" | tail -30 >&2
    fail=1
  fi
}

touched 'backend[/\\]'               && run "backend: go vet + go test" bash -c "cd '$ROOT/backend' && go vet ./... && go test ./..."
touched 'sdk[/\\]go'                 && run "sdk: go vet + go test"     bash -c "cd '$ROOT/sdk/go' && go vet ./... && go test ./..."
touched 'demo[/\\]payment-service-go' && run "demo service: go test"    bash -c "cd '$ROOT/demo/payment-service-go' && go vet ./... && go test ./..."
touched 'frontend[/\\]'              && run "frontend: tsc + eslint + vitest" bash -c "cd '$ROOT/frontend' && npx tsc -b --noEmit && npx eslint . && npx vitest run"
touched 'contracts[/\\]'             && run "contracts: validate + regenerate" bash "$ROOT/scripts/gen-contracts.sh"
touched 'demo[/\\]history'           && run "demo history: rebuild + verify" uv run --no-project python -I "$ROOT/scripts/build_demo_history.py" --verify
touched 'warden[/\\]'                && echo "note warden changed: run 'docker build -t tm-warden warden/' (ASan/UBSan + release tests)"

exit $fail
