#!/usr/bin/env bash
# G3 (PLAN_10_DAYS.md, DEC-065): the full demo on the compose stack in replay mode, no LLM key.
#   1. the four demo cases through the reproduce stage (tests/deploy/e2e_cases.sh, X06);
#   2. the headline: the refund case through the whole trial, which must end COMPLETED with
#      attempt 1 GUILTY (the fake fix) and the last attempt PROVEN, every agent message REPLAY.
# Usage: bash tests/deploy/g3_demo.sh [runs]   (default 3; G3 passes only if every run passes)
set -uo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
API=${TM_API:-http://127.0.0.1:18080/api/v1}
ADMIN="Authorization: Bearer ${TM_ADMIN_TOKEN:-dev-admin-token}"
RUNS=${1:-3}

mode=$(curl -sf "$API/healthz" | python -c "import json,sys;print(json.load(sys.stdin).get('llm_mode',''))")
if [ "$mode" != "replay" ]; then echo "FAIL  the API runs llm_mode=$mode; G3 runs in replay"; exit 1; fi

passed=0
for run in $(seq 1 "$RUNS"); do
  echo "===== run $run of $RUNS ($(date -u +%H:%M:%S) UTC)"
  ok=1
  rep=$(TM_E2E_MODE=reproduce_only bash tests/deploy/e2e_cases.sh 1 2 3 4) || ok=0
  echo "$rep"
  # Case 4 ends WAITING_FOR_CONTEXT, which is active: cancel it so the next run starts case 4
  # fresh instead of getting this investigation back (one active per incident, T04).
  waiting=$(echo "$rep" | sed -n 's/^PASS  missing_context: .*(\(inv_[0-9a-f]*\))$/\1/p')
  if [ -n "$waiting" ]; then
    curl -sf -X POST "$API/investigations/$waiting/cancel" -H "$ADMIN" >/dev/null || { echo "FAIL  cancel $waiting"; ok=0; }
  fi
  out=$(TM_E2E_MODE=reproduce_and_repair TM_E2E_POLLS=${TM_E2E_POLLS:-420} bash tests/deploy/e2e_cases.sh 3)
  echo "$out" | tail -n 2
  inv=$(echo "$out" | sed -n 's/^PASS  fake_fix_refund: .*(\(inv_[0-9a-f]*\))$/\1/p')
  if [ -z "$inv" ]; then
    ok=0
  else
    curl -sf "$API/investigations/$inv/events?after=0" -H "$ADMIN" | python -c "
import json,sys
items=json.load(sys.stdin)['items']
verdicts=[e['payload'].get('scope','').split(':')[0].split(' ')[0] for e in items if e['event_type']=='verdict']
agents=[(e['payload'].get('role'),e.get('provenance')) for e in items if e['event_type']=='agent_message']
bad=[a for a in agents if a[1]!='REPLAY']
print('       verdicts', verdicts, '| agent messages', len(agents), '| not REPLAY', bad)
ok = len(verdicts)>=2 and verdicts[0]=='GUILTY' and verdicts[-1]=='PROVEN' and len(agents)>=4 and not bad
sys.exit(0 if ok else 1)" || ok=0
  fi
  if [ "$ok" = 1 ]; then passed=$((passed+1)); echo "PASS  run $run"; else echo "FAIL  run $run"; fi
done
echo "----- G3: $passed of $RUNS runs passed"
[ "$passed" = "$RUNS" ]
