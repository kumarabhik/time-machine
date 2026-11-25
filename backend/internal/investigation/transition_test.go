package investigation_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/investigation"
	"timemachine/backend/internal/testdb"
)

func seedInvestigation(t *testing.T, status string) *pgxpool.Pool {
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
	} {
		if _, err := pool.Exec(context.Background(), s); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(context.Background(), `INSERT INTO investigations
		(id, incident_id, requested_by, status, mode, llm_mode, pinned_occurrence_id, policy_version, idempotency_key, request_hash)
		VALUES ('inv_1', 'inc_1', 'usr_1', $1, 'reproduce_and_repair', 'replay', 'evt_1', 'v1', 'k', 'h')`, status); err != nil {
		t.Fatal(err)
	}
	return pool
}

func transition(pool *pgxpool.Pool, from, to investigation.State, version int) (int, error) {
	var v int
	err := pgx.BeginFunc(context.Background(), pool, func(tx pgx.Tx) error {
		var err error
		v, err = investigation.Transition(context.Background(), tx, "inv_1", from, to, version, "")
		return err
	})
	return v, err
}

func TestTransition_GuardsStateAndVersion(t *testing.T) {
	pool := seedInvestigation(t, "QUEUED")
	v, err := transition(pool, investigation.Queued, investigation.CollectingEvidence, 1)
	if err != nil || v != 2 {
		t.Fatalf("legal transition: v=%d err=%v", v, err)
	}
	if _, err := transition(pool, investigation.Queued, investigation.CollectingEvidence, 1); !errors.Is(err, investigation.ErrConflict) {
		t.Fatalf("stale from-state/version: %v, want ErrConflict", err)
	}
	if _, err := transition(pool, investigation.CollectingEvidence, investigation.Validating, 2); !errors.Is(err, investigation.ErrIllegalTransition) {
		t.Fatalf("illegal edge: %v, want ErrIllegalTransition", err)
	}
	var started, completed bool
	_ = pool.QueryRow(context.Background(), `SELECT started_at IS NOT NULL, completed_at IS NOT NULL FROM investigations WHERE id = 'inv_1'`).Scan(&started, &completed)
	if !started || completed {
		t.Fatalf("timestamps: started=%v completed=%v", started, completed)
	}
}

// S14: cancel races completion; exactly one legal outcome commits.
func TestTransition_CancelRacesComplete(t *testing.T) {
	for range 20 {
		pool := seedInvestigation(t, "VALIDATING")
		var wg sync.WaitGroup
		results := make([]error, 2)
		for i, to := range []investigation.State{investigation.Completed, investigation.Cancelling} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, results[i] = transition(pool, investigation.Validating, to, 1)
			}()
		}
		wg.Wait()
		wins := 0
		for _, err := range results {
			switch {
			case err == nil:
				wins++
			case !errors.Is(err, investigation.ErrConflict):
				t.Fatalf("unexpected error %v", err)
			}
		}
		if wins != 1 {
			t.Fatalf("%d writers won the race, want exactly 1 (%v)", wins, results)
		}
		var status string
		_ = pool.QueryRow(context.Background(), `SELECT status FROM investigations WHERE id = 'inv_1'`).Scan(&status)
		if status != "COMPLETED" && status != "CANCELLING" {
			t.Fatalf("final status %s", status)
		}
	}
}

func TestTransition_FailureRecordsReason(t *testing.T) {
	pool := seedInvestigation(t, "REPRODUCING")
	err := pgx.BeginFunc(context.Background(), pool, func(tx pgx.Tx) error {
		_, err := investigation.Transition(context.Background(), tx, "inv_1", investigation.Reproducing, investigation.Failed, 1, "infra_unavailable: docker daemon down")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	var reason string
	var completed bool
	_ = pool.QueryRow(context.Background(), `SELECT failure_reason, completed_at IS NOT NULL FROM investigations WHERE id = 'inv_1'`).Scan(&reason, &completed)
	if reason != "infra_unavailable: docker daemon down" || !completed {
		t.Fatalf("reason=%q completed=%v", reason, completed)
	}
}
