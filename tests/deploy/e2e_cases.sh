#!/usr/bin/env bash
# X06 (design §28.5): the four v1 demo cases through the compose stack, reproduce stage only, so
# no agent is called. Each case ingests a deployment and one failure, starts an investigation and
# checks the honest end state:
#   1 zero installments (c1)  -> baseline MATCHED
#   2 missing customer (c2)   -> baseline MATCHED
#   3 fake fix refund (c3)    -> baseline MATCHED through the route's setup steps (DEC-058)
#   4 missing context (c1, request body not captured) -> never MATCHED; the gap is reported
# Usage: bash tests/deploy/e2e_cases.sh [case numbers...]   (default: all four)
set -uo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
API=${TM_API:-http://127.0.0.1:18080/api/v1}
ADMIN="Authorization: Bearer ${TM_ADMIN_TOKEN:-dev-admin-token}"
INGEST="Authorization: Bearer ${TM_INGEST_TOKEN:-dev-ingest-token}"
RUN=$(date +%s)
sha() { python -c "import json;print(json.load(open('var/repos/payment-service.commits.json'))['$1']['sha'])"; }

# run_case NAME COMMIT_KEY METHOD PATH ROUTE BODY_JSON_OR_EMPTY ERROR_TYPE FRAMES_JSON COMPLETENESS_JSON EXPECT_REGEX [ENVIRONMENT]
# The incident is chosen by error type, route template, commit and environment. An investigation
# pins the newest occurrence of its incident, so case 4 runs in staging: its own incident, never
# the one case 1 (and tests/deploy/e2e_trial.sh) replays.
run_case() {
  local name=$1 key=$2 method=$3 path=$4 route=$5 body=$6 etype=$7 frames=$8 completeness=$9 expect=${10} envname=${11:-production}
  local dep="deploy_${name}_${RUN}" commit; commit=$(sha "$key")
  curl -sf -X POST "$API/ingest/deployments" -H "$INGEST" -H 'Content-Type: application/json' -d "{
    \"deployment_id\":\"$dep\",\"service\":\"payment-service\",\"environment\":\"$envname\",
    \"commit_sha\":\"$commit\",\"deployed_at\":\"2026-11-24T11:15:00Z\"}" >/dev/null
  local bodyfield=""; [ -n "$body" ] && bodyfield=",\"body\":$body"
  local event="{\"events\":[{\"event_id\":\"${name}_${RUN}\",\"producer_id\":\"pay-1/$dep\",\"event_type\":\"http_request_failed\",
    \"schema_version\":1,\"service\":\"payment-service\",\"environment\":\"$envname\",\"deployment_id\":\"$dep\",
    \"occurred_at\":\"2026-11-24T11:20:00Z\",
    \"request\":{\"method\":\"$method\",\"path\":\"$path\",\"route_template\":\"$route\",\"headers\":{\"Content-Type\":\"application/json\"}$bodyfield},
    \"response\":{\"status\":500,\"outcome_class\":\"HTTP_500_RECOVERED\"},
    \"error\":{\"type\":\"$etype\",\"frames\":$frames},
    \"capture_completeness\":$completeness}]}"
  local ing; ing=$(curl -s -X POST "$API/ingest/events" -H "$INGEST" -H 'Content-Type: application/json' -d "$event")
  local inc; inc=$(curl -sf "$API/projects/prj_demo/incidents" -H "$ADMIN" | python -c "
import json,sys
items=json.load(sys.stdin)['items']
m=[i for i in items if i.get('error_type')=='$etype' and i.get('route_template')=='$route' and i.get('commit_sha')=='$commit' and i.get('environment')=='$envname']
print(m[0]['id'] if len(m)==1 else '')")
  if [ -z "$inc" ]; then echo "FAIL  $name: no single matching incident (ingest: $ing)"; return 1; fi
  local inv; inv=$(curl -s -X POST "$API/incidents/$inc/investigations" -H "$ADMIN" -H "Idempotency-Key: ${name}-$RUN" \
    -H 'Content-Type: application/json' -d '{"mode":"'"${TM_E2E_MODE:-reproduce_only}"'","allow_approximate_replay":true}' |
    python -c "import json,sys;d=json.load(sys.stdin);print(d.get('investigation_id') or d.get('existing_investigation_id') or '')")
  local s=""
  for _ in $(seq 1 "${TM_E2E_POLLS:-120}"); do
    s=$(curl -sf "$API/investigations/$inv" -H "$ADMIN" | python -c "import json,sys;d=json.load(sys.stdin);print(d['state'],d['dimensions']['reproduction_status'],d['dimensions']['replay_fidelity'])")
    case "$s" in COMPLETED*|INCONCLUSIVE*|FAILED*|CANCELLED*|UNRESOLVED*|WAITING_FOR_CONTEXT*) break;; esac
    sleep 2
  done
  if [[ "$s" =~ $expect ]]; then
    echo "PASS  $name: $s ($inv)"
  else
    echo "FAIL  $name: $s, want /$expect/ ($inv)"
    curl -sf "$API/investigations/$inv/events?after=0" -H "$ADMIN" | python -c "
import json,sys
for e in json.load(sys.stdin)['items']:
    p=e['payload']
    if e['event_type'] in ('replay_result','error','feasibility') or p.get('reason'):
        print('       ', e['event_type'], json.dumps({k:p[k] for k in ('reproduction_status','differences','message','reason','to') if k in p})[:400])"
    return 1
  fi
}

DIV="runtime.Error: integer divide by zero"
NIL="runtime.Error: invalid memory address or nil pointer dereference"
PAY_FRAMES='[{"function":"payment.CalculateInstallment","file":"payment/installment.go","line":12,"in_app":true},
  {"function":"payment.(*Service).Create.func1","file":"payment/service.go","line":0,"in_app":true},
  {"function":"store.(*Postgres).InTx.func1","file":"store/postgres.go","line":0,"in_app":true},
  {"function":"store.(*Postgres).InTx","file":"store/postgres.go","line":0,"in_app":true},
  {"function":"payment.(*Service).Create","file":"payment/service.go","line":0,"in_app":true},
  {"function":"api.(*Handler).createPayment","file":"api/handler.go","line":0,"in_app":true}]'
NIL_FRAMES='[{"function":"payment.(*Service).Create.func1","file":"payment/service.go","line":60,"in_app":true},
  {"function":"store.(*Postgres).InTx.func1","file":"store/postgres.go","line":0,"in_app":true},
  {"function":"store.(*Postgres).InTx","file":"store/postgres.go","line":0,"in_app":true},
  {"function":"payment.(*Service).Create","file":"payment/service.go","line":0,"in_app":true},
  {"function":"api.(*Handler).createPayment","file":"api/handler.go","line":0,"in_app":true}]'
REFUND_FRAMES='[{"function":"refund.(*Service).Refund.func1","file":"refund/service.go","line":76,"in_app":true},
  {"function":"store.(*Postgres).InTx.func1","file":"store/postgres.go","line":0,"in_app":true},
  {"function":"store.(*Postgres).InTx","file":"store/postgres.go","line":0,"in_app":true},
  {"function":"refund.(*Service).Refund","file":"refund/service.go","line":0,"in_app":true},
  {"function":"api.(*Handler).refundPayment","file":"api/handler.go","line":0,"in_app":true}]'

cases=("$@"); [ ${#cases[@]} -eq 0 ] && cases=(1 2 3 4)
pass=0; fail=0
for c in "${cases[@]}"; do
  case $c in
    1) run_case zero_installments c1 POST /api/payments "POST /api/payments" \
         '{"customer_id":"cus_p1","amount":1000,"currency":"USD","installments":0}' "$DIV" "$PAY_FRAMES" '{"request_body":"CAPTURED"}' '^COMPLETED MATCHED' ;;
    2) run_case missing_customer c2 POST /api/payments "POST /api/payments" \
         '{"customer_id":"cus_ghost","amount":1000,"currency":"USD","installments":1}' "$NIL" "$NIL_FRAMES" '{"request_body":"CAPTURED"}' '^COMPLETED MATCHED' ;;
    3) run_case fake_fix_refund c3 POST /api/payments/pay_prod_77/refund "POST /api/payments/{id}/refund" \
         '{"amount":1000}' "$DIV" "$REFUND_FRAMES" '{"request_body":"CAPTURED"}' '^COMPLETED MATCHED' ;;
    4) run_case missing_context c1 POST /api/payments "POST /api/payments" \
         '' "$DIV" "$PAY_FRAMES" '{"request_body":"MISSING"}' '^(WAITING_FOR_CONTEXT|INCONCLUSIVE|COMPLETED (NOT_ATTEMPTED|AMBIGUOUS|MISMATCHED))' staging ;;
  esac
  if [ $? -eq 0 ]; then pass=$((pass+1)); else fail=$((fail+1)); fi
done
echo "----- $pass passed, $fail failed"
[ $fail -eq 0 ]
