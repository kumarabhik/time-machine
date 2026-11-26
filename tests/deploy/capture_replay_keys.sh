#!/usr/bin/env bash
# Prints the replay keys the containerized worker really sends to the agent service for the
# demo's zero-installments incident (R07, review F-7). The keys are read from the agent service's
# gateway log (agents/src/agents/gateway_log.py), never computed here: the worker is the only
# component that computes a replay key (docs/WORK_SPLIT.md).
#
# Runs one investigation in reproduce_and_repair mode. Without a recording for the key, the
# Detective call is a replay miss (RECORDED_RESPONSE_UNAVAILABLE) and the investigation ends
# FAILED, which is expected here. Output lines: "<role> <replay_key>", as agents/recordings/
# required-keys.txt wants them.
#
# Needs the same setup as tests/deploy/e2e_reproduce.sh, plus the agents service running.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
API=${TM_API:-http://127.0.0.1:18080/api/v1}
ADMIN="Authorization: Bearer ${TM_ADMIN_TOKEN:-dev-admin-token}"
INGEST="Authorization: Bearer ${TM_INGEST_TOKEN:-dev-ingest-token}"
C1=$(python -c "import json;print(json.load(open('var/repos/payment-service.commits.json'))['c1']['sha'])")
RUN=$(date +%s)
LOG=/var/lib/agents/calls.jsonl
before=$(docker compose exec -T agents sh -c "test -f $LOG && wc -l < $LOG || echo 0" | tr -d '[:space:]')

curl -sf -X POST "$API/ingest/deployments" -H "$INGEST" -H 'Content-Type: application/json' -d "{
  \"deployment_id\":\"deploy_keys_$RUN\",\"service\":\"payment-service\",\"environment\":\"production\",
  \"commit_sha\":\"$C1\",\"deployed_at\":\"2026-11-24T11:15:00Z\"}" >/dev/null

curl -sf -X POST "$API/ingest/events" -H "$INGEST" -H 'Content-Type: application/json' -d "{\"events\":[{
  \"event_id\":\"keys_$RUN\",\"producer_id\":\"pay-1/deploy_keys_$RUN\",\"event_type\":\"http_request_failed\",
  \"schema_version\":1,\"service\":\"payment-service\",\"environment\":\"production\",
  \"deployment_id\":\"deploy_keys_$RUN\",\"occurred_at\":\"2026-11-24T11:20:00Z\",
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
INV=$(curl -s -X POST "$API/incidents/$INC/investigations" -H "$ADMIN" -H "Idempotency-Key: keys-$RUN" \
  -H 'Content-Type: application/json' -d '{"mode":"reproduce_and_repair","allow_approximate_replay":true}')
ID=$(echo "$INV" | python -c "import json,sys;d=json.load(sys.stdin);print(d.get('investigation_id') or '')")
if [[ -z "$ID" ]]; then echo "could not start an investigation: $INV" >&2; exit 1; fi
echo "incident $INC investigation $ID" >&2

S=""
for _ in $(seq 1 90); do
  S=$(curl -sf "$API/investigations/$ID" -H "$ADMIN" | python -c "import json,sys;print(json.load(sys.stdin)['state'])")
  case "$S" in COMPLETED|INCONCLUSIVE|FAILED|CANCELLED|UNRESOLVED|ANALYZING|GENERATING_PATCH) break;; esac
  sleep 2
done
echo "state: $S" >&2

docker compose exec -T agents sh -c "tail -n +$((before + 1)) $LOG" | python -c "
import json,sys
for line in sys.stdin:
    r=json.loads(line)
    print(r['role'], r['replay_key'], '#', r['outcome'], file=sys.stderr)
    print(r['role'], r['replay_key'])"
