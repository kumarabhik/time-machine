package investigation_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"

	"timemachine/backend/internal/investigation"
)

// DEC-063: StartRequest.Admit runs inside the insert's transaction. A refusal writes nothing (no
// investigation, no job) and is returned wrapped; an admitted start stores its session.
func TestStart_AdmitRefusalWritesNothingAndTheSessionIsStored(t *testing.T) {
	pool, store := seedIncident(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `INSERT INTO demo_sessions (id) VALUES ('ses_00000000000000000000000000000001')`); err != nil {
		t.Fatal(err)
	}
	limit := errors.New("over the limit")
	r := req("k1")
	r.SessionID = "ses_00000000000000000000000000000001"
	r.Admit = func(context.Context, pgx.Tx) error { return limit }
	if _, err := investigation.Start(ctx, pool, store, r, fixedNow); !errors.Is(err, limit) {
		t.Fatalf("err = %v, want the Admit error wrapped", err)
	}
	var invs, jobs int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM investigations), (SELECT count(*) FROM jobs)`).Scan(&invs, &jobs); err != nil {
		t.Fatal(err)
	}
	if invs != 0 || jobs != 0 {
		t.Fatalf("%d investigations and %d jobs after a refused start", invs, jobs)
	}

	called := false
	r.Admit = func(_ context.Context, tx pgx.Tx) error {
		called = tx != nil
		return nil
	}
	s, err := investigation.Start(ctx, pool, store, r, fixedNow)
	if err != nil || !called {
		t.Fatalf("Start = %v, admit called with a transaction = %v", err, called)
	}
	var session string
	if err := pool.QueryRow(ctx, `SELECT session_id FROM investigations WHERE id = $1`, s.InvestigationID).Scan(&session); err != nil || session != r.SessionID {
		t.Errorf("session_id = %q, %v", session, err)
	}

	again := r
	again.Admit = func(context.Context, pgx.Tx) error {
		t.Error("an idempotent replay must not be admitted again")
		return nil
	}
	if s2, err := investigation.Start(ctx, pool, store, again, fixedNow); err != nil || s2.InvestigationID != s.InvestigationID {
		t.Errorf("replay = %+v, %v", s2, err)
	}
}
