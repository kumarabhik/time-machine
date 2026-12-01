#!/usr/bin/env bash
# L03 fresh-install check (design §34.9: "Fresh docker compose up on an empty machine ... replay
# mode"). Brings up a separate project (tm-fresh) on brand-new volumes, builds the fixture
# template, and runs the end-to-end investigation against it. Your own stack and its data are
# never touched. The tm-fresh volumes are removed at the end unless KEEP=1.
#
# Prerequisites on the host (shared with the Docker daemon): scripts/build_images.sh and the
# demo history (scripts/build_demo_history.py).
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
export COMPOSE_PROJECT_NAME=tm-fresh
export COMPOSE_PATH_SEPARATOR=":"
export COMPOSE_FILE="docker-compose.yml:tests/deploy/fresh.override.yml"
cleanup() {
  if [ "${KEEP:-0}" != 1 ]; then docker compose down -v --remove-orphans >/dev/null 2>&1 || true; fi
}
trap cleanup EXIT

if docker volume ls -q | grep -q '^tm-fresh_'; then
  echo "tm-fresh volumes already exist; remove them first (docker compose -p tm-fresh down -v)" >&2
  exit 1
fi
echo "==> databases on fresh volumes"
docker compose up -d --build --wait tm-db sandbox-db
echo "==> fixture template"
bash scripts/build_fixture_template.sh >/dev/null
echo "==> api, worker, docker-proxy, agents"
docker compose up -d --build --wait docker-proxy api worker agents
for _ in $(seq 1 60); do curl -sf -o /dev/null http://127.0.0.1:28080/api/v1/healthz && break; sleep 1; done
echo "==> end-to-end investigation"
TM_API=http://127.0.0.1:28080/api/v1 bash tests/deploy/e2e_reproduce.sh
echo "==> R07: the whole demo replays from the committed recordings (replay mode, no key)"
TM_API=http://127.0.0.1:28080/api/v1 bash tests/deploy/g3_demo.sh "${FRESH_RUNS:-1}"
misses=$(docker compose exec -T agents sh -c 'grep -c RECORDED_RESPONSE_UNAVAILABLE /var/lib/agents/calls.jsonl || true' | tr -d '\r')
calls=$(docker compose exec -T agents sh -c 'grep -c "\"outcome\"" /var/lib/agents/calls.jsonl || true' | tr -d '\r')
echo "agent calls: $calls, recording misses: $misses"
[ "$misses" = 0 ] && [ "$calls" -gt 0 ]
echo "==> leftovers owned by this instance"
left=$(docker ps -aq --filter label=tm.owner=fresh | wc -l)
echo "containers left: $left"
[ "$left" -eq 0 ]
