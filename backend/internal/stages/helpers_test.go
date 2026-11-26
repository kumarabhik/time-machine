package stages_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/testdb"
)

// seedDemo creates one project, service, incident and a QUEUED investigation inv_1.
func seedDemo(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := testdb.New(t)
	for _, s := range []string{
		`INSERT INTO users (id, email, name, role) VALUES ('usr_1', 'a@x.test', 'A', 'admin')`,
		`INSERT INTO projects (id, name) VALUES ('prj_1', 'demo')`,
		`INSERT INTO repositories (id, project_id, provider, name, location) VALUES ('rep_1', 'prj_1', 'local', 'r', 'x')`,
		`INSERT INTO services (id, project_id, repository_id, name, runtime, registration, registration_hash) VALUES ('svc_1', 'prj_1', 'rep_1', 's', 'go', '{}', 'h')`,
		`INSERT INTO events (id, project_id, service_id, producer_id, source_event_id, event_type, schema_version, environment, occurred_at, payload, payload_digest)
		 VALUES ('evt_1', 'prj_1', 'svc_1', 'p', 'e', 'http_request_failed', 1, 'production', now(), '{}', 'sha256:0000000000000000000000000000000000000000000000000000000000000000')`,
		`INSERT INTO incidents (id, project_id, service_id, environment, fingerprint, fingerprint_version, error_type, severity, first_seen, last_seen)
		 VALUES ('inc_1', 'prj_1', 'svc_1', 'production', 'fp', 1, 'e', 'high', now(), now())`,
		`INSERT INTO investigations (id, incident_id, requested_by, mode, llm_mode, pinned_occurrence_id, policy_version, idempotency_key, request_hash)
		 VALUES ('inv_1', 'inc_1', 'usr_1', 'reproduce_only', 'replay', 'evt_1', 'v1', 'k', 'h')`,
	} {
		if _, err := pool.Exec(context.Background(), s); err != nil {
			t.Fatal(err)
		}
	}
	return pool
}

// ledgerLines returns "source=result" for every ledger entry of inv_1, in key order.
func ledgerLines(t *testing.T, pool *pgxpool.Pool) []string {
	t.Helper()
	rows, err := pool.Query(context.Background(), `SELECT source || '=' || result FROM evidence_ledger
		WHERE investigation_id = 'inv_1' ORDER BY substring(entry_key from 2)::int`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		_ = rows.Scan(&s)
		out = append(out, s)
	}
	return out
}

func hasLine(lines []string, want string) bool {
	for _, l := range lines {
		if l == want {
			return true
		}
	}
	return false
}
