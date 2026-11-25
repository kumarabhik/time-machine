#!/usr/bin/env bash
# Build the fixture TEMPLATE database on sandbox-db (roadmap D05, design doc §32.3, §33.6).
#
#   bash scripts/build_fixture_template.sh [template_name]
#
# Steps: create DB -> apply the service migrations -> load the fixture -> grant app/inspector ->
# mark as template with ALLOW_CONNECTIONS false (a template with a live connection cannot be
# cloned, scenario S17). Then smoke-test a clone and drop it.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
TEMPLATE="${1:-payments_tpl_v1}"
MIGRATIONS="$ROOT/demo/payment-service-go/migrations"
FIXTURE="$ROOT/demo/fixtures/payment-pre-state-v1.sql"

psql_sb() { docker compose -f "$ROOT/docker-compose.yml" exec -T sandbox-db psql -v ON_ERROR_STOP=1 -q -U sandbox "$@"; }

echo "==> (re)create $TEMPLATE"
psql_sb -d sandbox <<SQL
UPDATE pg_database SET datistemplate = false, datallowconn = true WHERE datname = '$TEMPLATE';
SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = '$TEMPLATE';
DROP DATABASE IF EXISTS $TEMPLATE;
CREATE DATABASE $TEMPLATE;
SQL

echo "==> migrations + fixture"
for f in "$MIGRATIONS"/*.sql; do psql_sb -d "$TEMPLATE" < "$f"; done
psql_sb -d "$TEMPLATE" < "$FIXTURE"
psql_sb -d "$TEMPLATE" <<'SQL'
GRANT USAGE ON SCHEMA public TO app, inspector;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO app;
GRANT SELECT ON ALL TABLES IN SCHEMA public TO inspector;
SQL

echo "==> freeze as template"
psql_sb -d sandbox -c "ALTER DATABASE $TEMPLATE WITH IS_TEMPLATE true ALLOW_CONNECTIONS false;"

echo "==> smoke test: clone, count rows, check roles, drop"
CLONE="smoke_${TEMPLATE}_$$"
psql_sb -d sandbox -c "CREATE DATABASE $CLONE TEMPLATE $TEMPLATE;"
COUNTS=$(psql_sb -d "$CLONE" -At -c "SELECT (SELECT count(*) FROM customers) || '/' || (SELECT count(*) FROM accounts) || '/' || (SELECT count(*) FROM payments);")
CAN_WRITE=$(docker compose -f "$ROOT/docker-compose.yml" exec -T -e PGPASSWORD=inspector sandbox-db \
  psql -h localhost -U inspector -d "$CLONE" -At -c "INSERT INTO payments (id) VALUES ('x');" 2>&1 || true)
psql_sb -d sandbox -c "DROP DATABASE $CLONE;"

echo "customers/accounts/payments in clone: $COUNTS"
[[ "$COUNTS" == "5/4/0" ]] || { echo "FAIL: unexpected fixture counts"; exit 1; }
[[ "$CAN_WRITE" == *"read-only transaction"* ]] || { echo "FAIL: inspector could write: $CAN_WRITE"; exit 1; }
echo "inspector write attempt rejected: read-only (ok)"
echo "OK: template $TEMPLATE ready"
