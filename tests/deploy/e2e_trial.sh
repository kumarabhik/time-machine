#!/usr/bin/env bash
# End-to-end trial on the compose stack (L04, G3): the demo's zero-installments incident in
# reproduce_and_repair mode, so the worker runs baseline, counterfactual, Detective, then the
# trial (Defense, Prosecutor, the case runner and the Judge). Prints every event and the verdicts.
# Needs the same setup as e2e_reproduce.sh. The LLM mode is whatever the stack runs (replay by
# default); a live run needs the user's approval of that run.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
API=${TM_API:-http://127.0.0.1:18080/api/v1}
ADMIN="Authorization: Bearer ${TM_ADMIN_TOKEN:-dev-admin-token}"
INGEST="Authorization: Bearer ${TM_INGEST_TOKEN:-dev-ingest-token}"
POLLS=${TM_E2E_POLLS:-360} # 2 s each: 12 minutes, past the 8-minute investigation cap
C1=$(python -c "import json;print(json.load(open('var/repos/payment-service.commits.json'))['c1']['sha'])")
RUN=$(date +%s)

curl -sf -X POST "$API/ingest/deployments" -H "$INGEST" -H 'Content-Type: application/json' -d "{
  \"deployment_id\":\"deploy_trial_$RUN\",\"service\":\"payment-service\",\"environment\":\"production\",
  \"commit_sha\":\"$C1\",\"deployed_at\":\"2026-11-24T11:15:00Z\"}" >/dev/null

curl -sf -X POST "$API/ingest/events" -H "$INGEST" -H 'Content-Type: application/json' -d "{\"events\":[{
  \"event_id\":\"trial_$RUN\",\"producer_id\":\"pay-1/deploy_trial_$RUN\",\"event_type\":\"http_request_failed\",
  \"schema_version\":1,\"service\":\"payment-service\",\"environment\":\"production\",
  \"deployment_id\":\"deploy_trial_$RUN\",\"occurred_at\":\"2026-11-24T11:20:00Z\",
  \"request\":{\"method\":\"POST\",\"path\":\"/api/payments\",\"route_template\":\"POST /api/payments\",
    \"headers\":{\"Content-Type\":\"application/json\"},
    \"body\":{\"customer_id\":\"cus_p1\",\"amount\":1000,\"currency\":\"USD\",\"installments\":0}},
  \"response\":{\"status\":500,\"outcome_class\":\"HTTP_500_RECOVERED\"},
  \"error\":{\"type\":\"runtime.Error: integer divide by zero\",\"frames\":[
    {\"function\":\"payment.CalculateInstallment\",\"file\":\"payment/installment.go\",\"line\":12,\"in_app\":true},
    {\"function\":\"payment.(*Service).Create.func1\",\"file\":\"payment/service.go\",\"line\":0,\"in_app\":true},
    {\"function\":\"store.(*Postgres).InTx.func1\",\"file\":\"store/postgres.go\",\"line\":0,\"in_app\":true},
    {\"function\":\"store.(*Postgres).InTx\",\"file\":\"store/postgres.go\",\"line\":0,\"in_app\":true},
    {\"function\":\"payment.(*Service).Create\",\"file\":\"payment/service.go\",\"line\":0,\"in_app\":true},
    {\"function\":\"api.(*Handler).createPayment\",\"file\":\"api/handler.go\",\"line\":0,\"in_app\":true}]}}]}" >/dev/null

INC=$(curl -sf "$API/projects/prj_demo/incidents" -H "$ADMIN" | python -c "
import json,sys
items=json.load(sys.stdin)['items']
print([i for i in items if i.get('error_type','').startswith('runtime.Error: integer divide')][0]['id'])")
INV=$(curl -s -X POST "$API/incidents/$INC/investigations" -H "$ADMIN" -H "Idempotency-Key: trial-$RUN" \
  -H 'Content-Type: application/json' -d '{"mode":"reproduce_and_repair","allow_approximate_replay":true}')
ID=$(echo "$INV" | python -c "import json,sys;d=json.load(sys.stdin);print(d.get('investigation_id') or d.get('existing_investigation_id'))")
echo "incident $INC investigation $ID start $(date -u +%H:%M:%S)"

S=""
for _ in $(seq 1 "$POLLS"); do
  S=$(curl -sf "$API/investigations/$ID" -H "$ADMIN" | python -c "import json,sys;d=json.load(sys.stdin);print(d['state'],d['dimensions']['reproduction_status'],d['dimensions'].get('candidate_verdict'))")
  case "$S" in COMPLETED*|INCONCLUSIVE*|FAILED*|CANCELLED*|UNRESOLVED*) break;; esac
  sleep 2
done
echo "final: $S at $(date -u +%H:%M:%S)"
curl -sf "$API/investigations/$ID/events?after=0" -H "$ADMIN" | python -c "
import json,sys
for e in json.load(sys.stdin)['items']:
    p=e['payload']
    keys=('to','reproduction_status','verdict','status','role','suite','state','message','kind','resource')
    print(' ', e['sequence'], e['created_at'][11:19] if e.get('created_at') else '', e['event_type'], e.get('provenance') or '',
          {k: p[k] for k in keys if k in p})"
case "$S" in COMPLETED*|UNRESOLVED*) exit 0;; *) exit 1;; esac
