#!/usr/bin/env bash
# Tests for scripts/kiro-hooks/guard-protected.sh (F04, ERR-012, Kiro RQ-11 / K-ERR-001).
# Each case pipes a PreToolUse payload into the guard and checks the exit code: 2 blocks, 0 allows.
#   bash tests/security/guard_protected_test.sh
set -uo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
GUARD=scripts/kiro-hooks/guard-protected.sh
pass=0 fail=0

check() { # name, want-exit, payload
  local got
  printf '%s' "$3" | bash "$GUARD" 2>/dev/null
  got=$?
  if [[ "$got" == "$2" ]]; then pass=$((pass + 1)); echo "ok    $1"; else fail=$((fail + 1)); echo "FAIL  $1: exit $got, want $2"; fi
}

wrap() { # tool, tool_input JSON
  printf '{"hook_event_name":"PreToolUse","cwd":"/w","session_id":"s","tool_name":"%s","tool_input":%s}' "$1" "$2"
}

# The original 8 cases (RES-015, ERR-012): protected targets in every path spelling are blocked.
check "protected test (posix)"            2 "$(wrap fs_write '{"path":"demo/protected-tests/payments-create.json","file_text":"{}"}')"
check "holdout (escaped windows)"         2 "$(wrap fs_write '{"path":"C:\\Users\\k\\time-machine-kiro\\demo\\holdouts\\payments-create.json","file_text":"{}"}')"
check "business contract"                 2 "$(wrap fs_write '{"path":"contracts/business/payments-create.yaml","file_text":"x"}')"
check "golden expectations"               2 "$(wrap fs_write '{"path":"tests/golden/g1.json","file_text":"x"}')"
check "service allowlist"                 2 "$(wrap fs_write '{"path":"demo/services/payment-service.yaml","file_text":"x"}')"
check "double slash"                      2 "$(wrap fs_write '{"path":"demo//holdouts//x.json","file_text":"x"}')"
check "normal source allowed"             0 "$(wrap fs_write '{"path":"backend/internal/judge/judge.go","file_text":"package judge\n"}')"
check "openapi allowed"                   0 "$(wrap fs_write '{"path":"contracts/openapi.yaml","file_text":"openapi: 3.0.3\n"}')"

# RQ-11 / K-ERR-001: a protected path inside multi-line file content is not a write to it.
check "comment naming a protected dir in a Go file (K-ERR-001)" 0 \
  "$(wrap fs_write '{"path":"backend/internal/judge/model.go","file_text":"package judge\n\n// Contracts live in contracts/business/ and are read-only.\nfunc x() {}\n"}')"
check "multi-line str_replace mentioning holdouts" 0 \
  "$(wrap str_replace '{"path":"backend/internal/trial/cases.go","old_str":"a\nb","new_str":"// never read demo/holdouts/ here\nb"}')"

# Still fail safe: the path field name is not documented (DEC-035), so any single-line value
# naming a protected path blocks, whatever its key, and nesting doesn't hide it.
check "unknown key name for the path"     2 "$(wrap write '{"target":"demo/holdouts/x.json","content":"a\nb"}')"
check "nested path value"                 2 "$(wrap write '{"edits":[{"file":"tests/golden/g7.json","text":"a\nb"}]}')"
check "single-line content naming a protected path (false positive kept)" 2 \
  "$(wrap fs_write '{"path":"notes.txt","file_text":"see demo/holdouts/ for details"}')"
# Unparsable payloads fall back to the whole-payload check.
check "not JSON, mentions a holdout"      2 'write demo/holdouts/x.json'
check "not JSON, harmless"                0 'write backend/x.go'

echo "----- $pass passed, $fail failed"
[[ $fail -eq 0 ]]
