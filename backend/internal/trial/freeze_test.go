package trial

// Spec task 4.4: the case set is frozen once per investigation (R3.7, R3.8, R3.14), on a real
// database. A fresh database per test (testdb); skipped when TM_TEST_DATABASE_URL is unset.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/testdb"
)

func seedInvestigations(t *testing.T) *pgxpool.Pool {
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
		 VALUES ('inv_1', 'inc_1', 'usr_1', 'reproduce_only', 'replay', 'evt_1', 'v1', 'k1', 'h')`,
		`INSERT INTO incidents (id, project_id, service_id, environment, fingerprint, fingerprint_version, error_type, severity, first_seen, last_seen)
		 VALUES ('inc_2', 'prj_1', 'svc_1', 'production', 'fp2', 1, 'e', 'high', now(), now())`,
		`INSERT INTO investigations (id, incident_id, requested_by, mode, llm_mode, pinned_occurrence_id, policy_version, idempotency_key, request_hash)
		 VALUES ('inv_2', 'inc_2', 'usr_1', 'reproduce_only', 'replay', 'evt_1', 'v1', 'k2', 'h2')`,
	} {
		if _, err := pool.Exec(context.Background(), s); err != nil {
			t.Fatal(err)
		}
	}
	return pool
}

func mixedBatch(t *testing.T) Validated {
	t.Helper()
	bad := validCase("P7", 5000, 3)
	bad["contract_rule"] = "no_such_rule"
	cases := append(goodSet(), bad)
	return validate(t, cases...)
}

func rowCount(t *testing.T, pool *pgxpool.Pool, inv string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM prosecutor_tests WHERE investigation_id = $1`, inv).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestFreeze_StoresAcceptedAndRejectedCasesWithTheirReasons(t *testing.T) {
	pool := seedInvestigations(t)
	ctx := context.Background()
	f, err := Freeze(ctx, pool, "inv_1", mixedBatch(t))
	if err != nil {
		t.Fatalf("Freeze: %v", err)
	}
	if len(f.Rows) != 7 || !strings.HasPrefix(f.Hash, "sha256:") {
		t.Fatalf("frozen = %d rows, hash %q", len(f.Rows), f.Hash)
	}
	if n := rowCount(t, pool, "inv_1"); n != 7 {
		t.Errorf("%d rows stored, want 7", n)
	}
	var accepted, rejected int
	for _, r := range f.Rows {
		switch r.Status {
		case "accepted":
			accepted++
			if r.RejectReason != "" {
				t.Errorf("accepted case %s has a reason %q", r.CaseID, r.RejectReason)
			}
		case "rejected":
			rejected++
			if r.RejectReason == "" || r.CaseID != "P7" || r.ContractRule != "no_such_rule" {
				t.Errorf("rejected row = %+v", r)
			}
		default:
			t.Errorf("row %s has status %q", r.CaseID, r.Status)
		}
	}
	if accepted != 6 || rejected != 1 {
		t.Errorf("%d accepted, %d rejected", accepted, rejected)
	}
	var visibility string
	if err := pool.QueryRow(ctx, `SELECT DISTINCT visibility FROM prosecutor_tests WHERE investigation_id = 'inv_1'`).Scan(&visibility); err != nil || visibility != "visible" {
		t.Errorf("visibility = %q, %v: Prosecutor cases are visible, never sealed", visibility, err)
	}
	for i := 1; i < len(f.Rows); i++ {
		if f.Rows[i-1].CaseID >= f.Rows[i].CaseID {
			t.Errorf("rows are not sorted by case id: %s, %s", f.Rows[i-1].CaseID, f.Rows[i].CaseID)
		}
	}
}

func TestFreeze_TheFirstFreezeWinsAndALaterOneChangesNothing(t *testing.T) {
	pool := seedInvestigations(t)
	ctx := context.Background()
	first, err := Freeze(ctx, pool, "inv_1", mixedBatch(t))
	if err != nil {
		t.Fatal(err)
	}
	other := validate(t, validCase("P1", 777, 7), invalidAmount("P2", 0), malformed("P3"))
	second, err := Freeze(ctx, pool, "inv_1", other)
	if err != nil {
		t.Fatalf("a second freeze must succeed and return the stored set: %v", err)
	}
	if second.Hash != first.Hash || len(second.Rows) != len(first.Rows) {
		t.Errorf("second freeze returned %d rows, hash %s; want the first set (%d rows, %s)", len(second.Rows), second.Hash, len(first.Rows), first.Hash)
	}
	if n := rowCount(t, pool, "inv_1"); n != 7 {
		t.Errorf("%d rows after the second freeze, want 7", n)
	}
	loaded, ok, err := LoadFrozen(ctx, pool, "inv_1")
	if err != nil || !ok || loaded.Hash != first.Hash {
		t.Errorf("LoadFrozen = %+v, %v, %v", loaded, ok, err)
	}
}

func TestFreeze_NothingFrozenYet(t *testing.T) {
	pool := seedInvestigations(t)
	if _, ok, err := LoadFrozen(context.Background(), pool, "inv_1"); err != nil || ok {
		t.Errorf("LoadFrozen on an empty investigation = %v, %v; want false, nil", ok, err)
	}
}

func TestFreeze_AnotherInvestigationHasItsOwnSet(t *testing.T) {
	pool := seedInvestigations(t)
	ctx := context.Background()
	a, err := Freeze(ctx, pool, "inv_1", validate(t, goodSet()...))
	if err != nil {
		t.Fatal(err)
	}
	b, err := Freeze(ctx, pool, "inv_2", validate(t, append(goodSet()[:5], validCase("P6", 4242, 5))...))
	if err != nil {
		t.Fatal(err)
	}
	if a.Hash == b.Hash {
		t.Error("two different case sets must have different hashes")
	}
	if rowCount(t, pool, "inv_1") != 6 || rowCount(t, pool, "inv_2") != 6 {
		t.Error("each investigation keeps its own rows")
	}
}

func TestFreeze_TheHashIsStableAndSensitive(t *testing.T) {
	pool := seedInvestigations(t)
	ctx := context.Background()
	f, err := Freeze(ctx, pool, "inv_1", validate(t, goodSet()...))
	if err != nil {
		t.Fatal(err)
	}
	loaded, _, err := LoadFrozen(ctx, pool, "inv_1")
	if err != nil || loaded.Hash != f.Hash {
		t.Fatalf("the hash of the stored rows must equal the hash returned at freeze: %s vs %s (%v)", loaded.Hash, f.Hash, err)
	}
	t.Run("the same rows in another order hash the same", func(t *testing.T) {
		rev := append([]Row(nil), f.Rows...)
		for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
			rev[i], rev[j] = rev[j], rev[i]
		}
		got, err := SetHash(rev)
		if err != nil || got != f.Hash {
			t.Errorf("SetHash(reversed) = %s, %v; want %s", got, err, f.Hash)
		}
	})
	t.Run("the same JSON with the keys in another order hashes the same", func(t *testing.T) {
		rows := append([]Row(nil), f.Rows...)
		var m map[string]any
		_ = json.Unmarshal(rows[0].Case, &m)
		reordered, _ := json.Marshal(m) // Go sorts map keys
		rows[0].Case = json.RawMessage(strings.Replace(string(reordered), "{", "{ ", 1))
		got, err := SetHash(rows)
		if err != nil || got != f.Hash {
			t.Errorf("SetHash = %s, %v; want %s", got, err, f.Hash)
		}
	})
	t.Run("a changed case changes the hash", func(t *testing.T) {
		rows := append([]Row(nil), f.Rows...)
		rows[0].Case = json.RawMessage(strings.Replace(string(rows[0].Case), "intent of", "other intent of", 1))
		got, _ := SetHash(rows)
		if got == f.Hash {
			t.Error("changing the text of a case must change the hash")
		}
	})
	t.Run("a changed status or reason changes the hash", func(t *testing.T) {
		rows := append([]Row(nil), f.Rows...)
		rows[0].Status, rows[0].RejectReason = "rejected", "because"
		got, _ := SetHash(rows)
		if got == f.Hash {
			t.Error("a rejected case is part of the set")
		}
	})
	t.Run("a removed row changes the hash", func(t *testing.T) {
		got, _ := SetHash(f.Rows[1:])
		if got == f.Hash {
			t.Error("dropping a case must change the hash")
		}
	})
}

func TestFreeze_AConcurrentFreezeStoresExactlyOneWholeSet(t *testing.T) {
	pool := seedInvestigations(t)
	ctx := context.Background()
	batches := []Validated{
		validate(t, goodSet()...),
		validate(t, validCase("P1", 111, 3), validCase("P2", 222, 3), validCase("P3", 333, 3)),
		validate(t, invalidAmount("P1", 0), malformed("P2")),
		validate(t, validCase("P1", 444, 2), invalidInstallments("P2", -5), invalidAmount("P3", 0), malformed("P4")),
	}
	var wg sync.WaitGroup
	hashes := make([]string, 12)
	errs := make([]error, 12)
	for i := range hashes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			f, err := Freeze(ctx, pool, "inv_1", batches[i%len(batches)])
			hashes[i], errs[i] = f.Hash, err
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("freeze %d: %v", i, err)
		}
		if hashes[i] != hashes[0] {
			t.Errorf("freeze %d returned another set: %s vs %s", i, hashes[i], hashes[0])
		}
	}
	loaded, ok, err := LoadFrozen(ctx, pool, "inv_1")
	if err != nil || !ok || loaded.Hash != hashes[0] {
		t.Fatalf("stored set %s differs from what the callers got (%s): rows from two batches were mixed (%v)", loaded.Hash, hashes[0], err)
	}
	sizes := map[int]bool{6: true, 3: true, 2: true, 4: true}
	if !sizes[len(loaded.Rows)] {
		t.Errorf("%d rows is the size of no single batch: a partial or mixed freeze", len(loaded.Rows))
	}
}

func TestFreeze_TheStoredCaseCarriesTheTrialsVariedDecision(t *testing.T) {
	pool := seedInvestigations(t)
	copyOfCaptured := pcase("P1", "invalid_installments", payment("cus_a", 1000, "USD", 0), expectOf([]int{400, 422}, "INVALID_INSTALLMENTS", rowsUntouched, 0))
	copyOfCaptured["varies_from_capture"] = true // the agent's claim, wrong
	f, err := Freeze(context.Background(), pool, "inv_1", validate(t, copyOfCaptured))
	if err != nil {
		t.Fatal(err)
	}
	var stored struct {
		Varies bool `json:"varies_from_capture"`
	}
	if err := json.Unmarshal(f.Rows[0].Case, &stored); err != nil || stored.Varies {
		t.Errorf("stored varies_from_capture = %v (%v), want the trial's false", stored.Varies, err)
	}
}

func TestFrozen_ValidatedRebuildsTheAdequacyFromTheStoredRows(t *testing.T) {
	pool := seedInvestigations(t)
	ctx := context.Background()
	orig := mixedBatch(t)
	if _, err := Freeze(ctx, pool, "inv_1", orig); err != nil {
		t.Fatal(err)
	}
	loaded, _, err := LoadFrozen(ctx, pool, "inv_1")
	if err != nil {
		t.Fatal(err)
	}
	got, err := loaded.Validated(contractOf(t, "payments-create.yaml"))
	if err != nil {
		t.Fatalf("Validated: %v", err)
	}
	if got.Adequacy != orig.Adequacy {
		t.Errorf("adequacy = %+v, want %+v", got.Adequacy, orig.Adequacy)
	}
	if len(got.Accepted()) != 6 {
		t.Errorf("accepted = %d, want 6", len(got.Accepted()))
	}
	for _, c := range got.Cases {
		if c.CaseID == "P7" && (c.Accepted || c.RejectReason == "") {
			t.Errorf("the rejected case must come back rejected with its reason: %+v", c)
		}
	}
	t.Run("a contract that lacks a stored rule is an error, never a silent pass", func(t *testing.T) {
		if _, err := loaded.Validated(contractOf(t, "payments-refund.yaml")); err == nil {
			t.Error("rebuilding against another contract must fail")
		}
	})
}

// The prosecute stage freezes inside the worker's completion transaction: if that transaction
// fails or is discarded (a lost lease, a cancel), no case may remain.
func TestFreezeTx_FollowsTheCallersTransaction(t *testing.T) {
	pool := seedInvestigations(t)
	ctx := context.Background()
	v := validate(t, goodSet()...)
	t.Run("a rolled-back transaction leaves nothing", func(t *testing.T) {
		boom := errors.New("lease lost")
		err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			if _, err := FreezeTx(ctx, tx, "inv_1", v); err != nil {
				return err
			}
			return boom
		})
		if !errors.Is(err, boom) {
			t.Fatalf("error = %v", err)
		}
		if n := rowCount(t, pool, "inv_1"); n != 0 {
			t.Errorf("%d rows after a rollback, want 0", n)
		}
		if _, ok, _ := LoadFrozen(ctx, pool, "inv_1"); ok {
			t.Error("nothing may be frozen after a rollback")
		}
	})
	t.Run("a committed transaction stores the set and returns its hash", func(t *testing.T) {
		var f Frozen
		if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			var err error
			f, err = FreezeTx(ctx, tx, "inv_1", v)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		loaded, ok, err := LoadFrozen(ctx, pool, "inv_1")
		if err != nil || !ok || loaded.Hash != f.Hash || len(f.Rows) != 6 {
			t.Errorf("stored %+v, ok %v, err %v; returned %d rows, hash %s", loaded.Hash, ok, err, len(f.Rows), f.Hash)
		}
	})
	t.Run("it agrees with Freeze", func(t *testing.T) {
		g, err := Freeze(ctx, seedInvestigations(t), "inv_2", v)
		if err != nil {
			t.Fatal(err)
		}
		loaded, _, _ := LoadFrozen(ctx, pool, "inv_1")
		if g.Hash != loaded.Hash {
			t.Errorf("Freeze and FreezeTx hash the same set differently: %s vs %s", g.Hash, loaded.Hash)
		}
	})
}
