package ledger_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/ledger"
	"timemachine/backend/internal/testdb"
)

func seed(t *testing.T) *pgxpool.Pool {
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

func appendTx(t *testing.T, pool *pgxpool.Pool, entries ...ledger.Entry) ([]string, error) {
	t.Helper()
	var keys []string
	err := pgx.BeginFunc(context.Background(), pool, func(tx pgx.Tx) error {
		var err error
		keys, err = ledger.Append(context.Background(), tx, "inv_1", entries...)
		return err
	})
	return keys, err
}

func TestAppendNumbersAndLists(t *testing.T) {
	pool := seed(t)
	keys, err := appendTx(t, pool,
		ledger.Entry{Source: "historical_commit", Observed: "c1", Digest: "sha256:aa", Result: ledger.Info},
		ledger.Entry{Source: "baseline_observation", Expected: "HTTP_500_RECOVERED", Observed: "HTTP_500_RECOVERED", Result: ledger.Pass})
	if err != nil || len(keys) != 2 || keys[0] != "E001" || keys[1] != "E002" {
		t.Fatalf("keys %v, %v", keys, err)
	}
	keys, _ = appendTx(t, pool, ledger.Entry{Source: "hypothesis", Result: ledger.Info})
	if keys[0] != "E003" {
		t.Fatalf("continued numbering: %v", keys)
	}
	got, err := ledger.List(context.Background(), pool, "prj_1", "inv_1")
	if err != nil || len(got) != 3 || got[1].Expected != "HTTP_500_RECOVERED" || got[0].Digest != "sha256:aa" {
		t.Fatalf("list %+v, %v", got, err)
	}
	if _, err := ledger.List(context.Background(), pool, "prj_other", "inv_1"); !errors.Is(err, ledger.ErrNotFound) {
		t.Fatalf("other project: %v", err)
	}
}

func TestAppendRefusesInvalidAndIsAppendOnly(t *testing.T) {
	pool := seed(t)
	for _, e := range []ledger.Entry{{Source: "", Result: ledger.Info}, {Source: "x", Result: "MAYBE"}} {
		if _, err := appendTx(t, pool, e); err == nil {
			t.Errorf("invalid entry %+v accepted", e)
		}
	}
	if _, err := appendTx(t, pool, ledger.Entry{Source: "x", Result: ledger.Fail}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `UPDATE evidence_ledger SET result = 'PASS'`); err == nil {
		t.Fatal("a ledger entry was changed")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM evidence_ledger`); err == nil {
		t.Fatal("a ledger entry was deleted")
	}
}

func TestConcurrentAppendsGetDistinctKeys(t *testing.T) {
	pool := seed(t)
	var wg sync.WaitGroup
	errs := make([]error, 10)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = appendTx(t, pool, ledger.Entry{Source: "s", Result: ledger.Info})
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	got, _ := ledger.List(context.Background(), pool, "prj_1", "inv_1")
	if len(got) != 10 || got[9].Key != "E010" {
		t.Fatalf("got %d entries, last %v", len(got), got[len(got)-1].Key)
	}
}
