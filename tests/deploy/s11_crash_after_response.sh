#!/usr/bin/env bash
# X04 S11 (design §33.19, §33.9): "crash after model response -> recover or record UNCERTAIN",
# across both processes. A separate agents container (the compose image, fake provider, live
# mode, its own volume, port 28090) answers a Go agentclient call; the worker "crashes" before
# using the answer; the agents container is restarted; the retried call, with the same
# idempotency key, must get the same answer, served from the persisted idempotency store.
# The developer's compose stack is never touched. Needs: docker compose build agents.
set -euo pipefail
# Git Bash on Windows rewrites /container/paths into Windows paths; this turns that off.
export MSYS_NO_PATHCONV=1
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
NAME=tm-s11-agents
VOL=tm-s11-agents-data
OUT=$(mktemp)
cleanup() { docker rm -f "$NAME" >/dev/null 2>&1 || true; docker volume rm "$VOL" >/dev/null 2>&1 || true; rm -f "$OUT"; }
trap cleanup EXIT
cleanup

image=$(docker compose images -q agents | head -n 1)
[ -n "$image" ] || { echo "FAIL  no agents image; run docker compose build agents"; exit 1; }
docker volume create "$VOL" >/dev/null
docker run -d --name "$NAME" -p 127.0.0.1:28090:18090 -v "$VOL":/var/lib/agents \
  -e LLM_MODE=live -e LLM_PROVIDER=fake -e AGENT_DATA_DIR=/var/lib/agents "$image" >/dev/null
wait_up() {
  for _ in $(seq 1 60); do curl -sf http://127.0.0.1:28090/healthz >/dev/null && return 0; sleep 1; done
  echo "FAIL  agents did not come up"; docker logs "$NAME" | tail -n 20; return 1
}
wait_up

phase() {
  (cd backend && TM_S11_AGENTS_URL=http://127.0.0.1:28090 TM_S11_PHASE=$1 TM_S11_OUT=$OUT \
    go test -count=1 -run TestS11_ARetryAfterACrashGetsTheSameAnswer ./internal/agentclient/ 2>&1 | grep -v "^=== RUN") || true
}
echo "==> phase 1: the model answers; the worker crashes before using the answer"
phase 1
stored=$(docker exec "$NAME" python -c "import sqlite3;c=sqlite3.connect('/var/lib/agents/idempotency.sqlite3');print(c.execute(\"SELECT count(*), group_concat(call_state) FROM agent_results\").fetchone())")
echo "    idempotency store after phase 1: $stored"
echo "==> the agent service restarts"
docker restart "$NAME" >/dev/null
wait_up
echo "==> phase 2: the retried call (same idempotency key)"
result=$(phase 2)
echo "$result"
after=$(docker exec "$NAME" python -c "import sqlite3;c=sqlite3.connect('/var/lib/agents/idempotency.sqlite3');print(c.execute(\"SELECT count(*), group_concat(call_state) FROM agent_results\").fetchone())")
calls=$(docker exec "$NAME" sh -c 'grep -c "\"role\":\"detective\"" /var/lib/agents/calls.jsonl || true')
echo "    idempotency store after phase 2: $after; gateway log detective calls: $calls"
if echo "$result" | grep -q '^ok' && [ "$stored" = "(1, 'COMPLETED')" ] && [ "$after" = "(1, 'COMPLETED')" ]; then
  echo "PASS  S11: the retry after a crash got the stored answer"
else
  echo "FAIL  S11"; exit 1
fi
