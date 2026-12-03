package ledger_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/ledger"
)

// Hash-linked ledger tests (design A33.17, roadmap P2-28). A tamper is simulated the way an
// attacker with database access would do it: switch the append-only trigger off, then edit.

func verify(t *testing.T, pool *pgxpool.Pool, a *ledger.Anchors) ledger.Verification {
	t.Helper()
	v, err := ledger.Verify(context.Background(), pool, a, "prj_1", "inv_1")
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	return v
}

func tamper(t *testing.T, pool *pgxpool.Pool, stmts ...string) {
	t.Helper()
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `ALTER TABLE evidence_ledger DISABLE TRIGGER evidence_ledger_append_only`); err != nil {
		t.Fatal(err)
	}
	for _, s := range stmts {
		if _, err := pool.Exec(ctx, s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
}

func fiveEntries(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	for _, e := range []ledger.Entry{
		{Source: "historical_commit", Observed: "c1", Digest: "sha256:aa", Result: ledger.Info},
		{Source: "baseline_observation", Expected: "HTTP_500", Observed: "HTTP_500", Result: ledger.Pass},
		{Source: "hypothesis", Result: ledger.Info},
		{Source: "candidate_patch", Digest: "sha256:bb", Result: ledger.Info},
		{Source: "final_verification", Expected: "PROVEN", Observed: "PROVEN", Result: ledger.Pass},
	} {
		if _, err := appendTx(t, pool, e); err != nil {
			t.Fatal(err)
		}
	}
}

func TestChainEveryEntryCoversThePreviousHash(t *testing.T) {
	pool := seed(t)
	if v := verify(t, pool, nil); v.Status != ledger.StatusEmpty || v.Entries != 0 {
		t.Fatalf("empty ledger: %+v", v)
	}
	fiveEntries(t, pool)

	rows, err := pool.Query(context.Background(), `SELECT entry_key, prev_hash, entry_hash FROM evidence_ledger WHERE investigation_id = 'inv_1' ORDER BY entry_key`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	prev := ledger.Genesis("inv_1")
	n := 0
	for rows.Next() {
		var key, p, h string
		if err := rows.Scan(&key, &p, &h); err != nil {
			t.Fatal(err)
		}
		if p != prev {
			t.Errorf("%s prev_hash = %s, want %s", key, p, prev)
		}
		if h == p {
			t.Errorf("%s hash equals its parent's", key)
		}
		prev = h
		n++
	}
	if n != 5 {
		t.Fatalf("rows = %d", n)
	}
	v := verify(t, pool, nil)
	if v.Status != ledger.StatusValid || v.Chained != 5 || v.Legacy != 0 || v.HeadKey != "E005" || v.HeadHash != prev || v.Failure != nil {
		t.Fatalf("verification %+v", v)
	}
	if v.Anchor.Status != ledger.NotAnchored {
		t.Errorf("anchor = %s without an anchor store", v.Anchor.Status)
	}
}

func TestChainOneTransactionWithSeveralEntriesChains(t *testing.T) {
	pool := seed(t)
	if _, err := appendTx(t, pool,
		ledger.Entry{Source: "a", Result: ledger.Info}, ledger.Entry{Source: "b", Result: ledger.Info}, ledger.Entry{Source: "c", Result: ledger.Info}); err != nil {
		t.Fatal(err)
	}
	if v := verify(t, pool, nil); v.Status != ledger.StatusValid || v.Chained != 3 {
		t.Fatalf("%+v", v)
	}
}

func TestChainConcurrentAppendsStayOneChain(t *testing.T) {
	pool := seed(t)
	var wg sync.WaitGroup
	errs := make([]error, 12)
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
	if v := verify(t, pool, nil); v.Status != ledger.StatusValid || v.Chained != 12 {
		t.Fatalf("%+v", v)
	}
}

func TestChainRefusesAFork(t *testing.T) {
	pool := seed(t)
	fiveEntries(t, pool)
	// A sixth row on the parent the second entry already uses must be refused by the database.
	_, err := pool.Exec(context.Background(), `INSERT INTO evidence_ledger (id, investigation_id, entry_key, source, result, prev_hash, entry_hash)
		SELECT 'led_fork', investigation_id, 'E006', 'fork', 'INFO', prev_hash, 'sha256:' || repeat('a', 64)
		FROM evidence_ledger WHERE entry_key = 'E002'`)
	if err == nil {
		t.Fatal("two entries on one parent were accepted")
	}
}

func TestTamperedRowFailsClosed(t *testing.T) {
	cases := []struct {
		name    string
		stmts   []string
		wantKey string
		reason  string
	}{
		{"an edited observed value", []string{`UPDATE evidence_ledger SET observed = 'edited' WHERE entry_key = 'E003'`}, "E003", "hash"},
		{"an edited result", []string{`UPDATE evidence_ledger SET result = 'PASS' WHERE entry_key = 'E004'`}, "E004", "hash"},
		{"an edited timestamp", []string{`UPDATE evidence_ledger SET created_at = created_at + interval '1 second' WHERE entry_key = 'E002'`}, "E002", "hash"},
		{"an edited digest", []string{`UPDATE evidence_ledger SET digest = 'sha256:ff' WHERE entry_key = 'E004'`}, "E004", "hash"},
		{"a deleted middle row (gap)", []string{`DELETE FROM evidence_ledger WHERE entry_key = 'E003'`}, "E003", "gap"},
		{"a deleted first row", []string{`DELETE FROM evidence_ledger WHERE entry_key = 'E001'`}, "E001", "gap"},
		{"two rows exchanged (reorder)", []string{
			`UPDATE evidence_ledger SET entry_key = 'E999' WHERE entry_key = 'E002'`,
			`UPDATE evidence_ledger SET entry_key = 'E002' WHERE entry_key = 'E003'`,
			`UPDATE evidence_ledger SET entry_key = 'E003' WHERE entry_key = 'E999'`,
		}, "E002", "hash"},
		{"a hash stripped from an edited row", []string{`ALTER TABLE evidence_ledger DROP CONSTRAINT evidence_ledger_chain_pair`,
			`UPDATE evidence_ledger SET observed = 'edited', prev_hash = NULL, entry_hash = NULL WHERE entry_key = 'E004'`}, "E004", "unchained"},
		{"a parent pointer changed", []string{`UPDATE evidence_ledger SET prev_hash = 'sha256:' || repeat('0', 64) WHERE entry_key = 'E003'`}, "E003", "prev"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pool := seed(t)
			fiveEntries(t, pool)
			if v := verify(t, pool, nil); v.Status != ledger.StatusValid {
				t.Fatalf("before the tamper: %+v", v)
			}
			tamper(t, pool, tc.stmts...)
			v := verify(t, pool, nil)
			if v.Status != ledger.StatusBroken || v.Failure == nil {
				t.Fatalf("a tampered ledger verified: %+v", v)
			}
			if v.Failure.EntryKey != tc.wantKey || !strings.Contains(v.Failure.Reason, tc.reason) {
				t.Errorf("failure = %+v, want entry %s mentioning %q", *v.Failure, tc.wantKey, tc.reason)
			}
		})
	}
}

func TestDeletedTailIsOnlyCaughtByTheAnchor(t *testing.T) {
	pool := seed(t)
	fiveEntries(t, pool)
	anchors := &ledger.Anchors{Dir: t.TempDir()}
	a, err := ledger.AnchorHead(context.Background(), pool, anchors, "prj_1", "inv_1")
	if err != nil || a.HeadKey != "E005" || a.Entries != 5 {
		t.Fatalf("anchor %+v, %v", a, err)
	}
	if v := verify(t, pool, anchors); v.Status != ledger.StatusValid || v.Anchor.Status != ledger.Anchored {
		t.Fatalf("anchored chain: %+v", v)
	}

	tamper(t, pool, `DELETE FROM evidence_ledger WHERE entry_key IN ('E004', 'E005')`)
	if v := verify(t, pool, nil); v.Status != ledger.StatusValid {
		t.Fatalf("without an anchor a deleted tail cannot be seen, got %+v", v)
	}
	v := verify(t, pool, anchors)
	if v.Status != ledger.StatusBroken || v.Anchor.Status != ledger.AnchorMismatch {
		t.Fatalf("a deleted tail passed the anchor: %+v", v)
	}
}

func TestAnchorCatchesAConsistentRewriteOfTheWholeChain(t *testing.T) {
	pool := seed(t)
	fiveEntries(t, pool)
	anchors := &ledger.Anchors{Dir: t.TempDir()}
	if _, err := ledger.AnchorHead(context.Background(), pool, anchors, "prj_1", "inv_1"); err != nil {
		t.Fatal(err)
	}
	// The attacker edits E002 and recomputes every later hash, so the chain alone looks fine.
	entries, err := ledger.List(context.Background(), pool, "prj_1", "inv_1")
	if err != nil {
		t.Fatal(err)
	}
	entries[1].Observed = "rewritten"
	prev := ledger.Genesis("inv_1")
	tamper(t, pool, `ALTER TABLE evidence_ledger DISABLE TRIGGER USER`)
	for _, e := range entries {
		h := ledger.ChainHash("inv_1", prev, e)
		if _, err := pool.Exec(context.Background(), `UPDATE evidence_ledger SET observed = NULLIF($2, ''), prev_hash = $3, entry_hash = $4 WHERE investigation_id = 'inv_1' AND entry_key = $1`,
			e.Key, e.Observed, prev, h); err != nil {
			t.Fatal(err)
		}
		prev = h
	}
	if v := verify(t, pool, nil); v.Status != ledger.StatusValid {
		t.Fatalf("test setup: the rewritten chain should be self-consistent, got %+v", v)
	}
	v := verify(t, pool, anchors)
	if v.Status != ledger.StatusBroken || v.Anchor.Status != ledger.AnchorMismatch {
		t.Fatalf("a rewritten chain passed the anchor: %+v", v)
	}
}

func TestAnchorStaysValidWhileTheLedgerGrows(t *testing.T) {
	pool := seed(t)
	fiveEntries(t, pool)
	anchors := &ledger.Anchors{Dir: t.TempDir()}
	if _, err := ledger.AnchorHead(context.Background(), pool, anchors, "prj_1", "inv_1"); err != nil {
		t.Fatal(err)
	}
	if _, err := appendTx(t, pool, ledger.Entry{Source: "jury", Result: ledger.Info}); err != nil {
		t.Fatal(err)
	}
	v := verify(t, pool, anchors)
	if v.Status != ledger.StatusValid || v.Anchor.Status != ledger.Anchored || v.Anchor.HeadKey != "E005" || v.HeadKey != "E006" {
		t.Fatalf("%+v", v)
	}
}

func TestAnchorFailsClosed(t *testing.T) {
	t.Run("a broken chain is not anchored", func(t *testing.T) {
		pool := seed(t)
		fiveEntries(t, pool)
		tamper(t, pool, `UPDATE evidence_ledger SET observed = 'edited' WHERE entry_key = 'E002'`)
		anchors := &ledger.Anchors{Dir: t.TempDir()}
		if _, err := ledger.AnchorHead(context.Background(), pool, anchors, "prj_1", "inv_1"); !errors.Is(err, ledger.ErrBroken) {
			t.Fatalf("err = %v", err)
		}
		if entries, _ := os.ReadDir(anchors.Dir); len(entries) != 0 {
			t.Errorf("an anchor file was written for a broken chain")
		}
	})
	t.Run("an empty or legacy-only ledger is not anchored", func(t *testing.T) {
		pool := seed(t)
		if _, err := ledger.AnchorHead(context.Background(), pool, &ledger.Anchors{Dir: t.TempDir()}, "prj_1", "inv_1"); !errors.Is(err, ledger.ErrNothingToAnchor) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("a malformed anchor file is an error, not success", func(t *testing.T) {
		pool := seed(t)
		fiveEntries(t, pool)
		anchors := &ledger.Anchors{Dir: t.TempDir()}
		if err := os.WriteFile(filepath.Join(anchors.Dir, "inv_1.jsonl"), []byte("not json\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		v := verify(t, pool, anchors)
		if v.Status != ledger.StatusBroken || v.Anchor.Status != ledger.AnchorError {
			t.Fatalf("%+v", v)
		}
	})
	t.Run("another investigation's id cannot escape the folder", func(t *testing.T) {
		anchors := &ledger.Anchors{Dir: t.TempDir()}
		if _, err := anchors.Read("../x"); err == nil {
			t.Fatal("a path outside the anchor folder was accepted")
		}
	})
	t.Run("the project must own the investigation", func(t *testing.T) {
		pool := seed(t)
		if _, err := ledger.Verify(context.Background(), pool, nil, "prj_other", "inv_1"); !errors.Is(err, ledger.ErrNotFound) {
			t.Fatalf("err = %v", err)
		}
		if _, err := ledger.AnchorHead(context.Background(), pool, &ledger.Anchors{Dir: t.TempDir()}, "prj_other", "inv_1"); !errors.Is(err, ledger.ErrNotFound) {
			t.Fatalf("err = %v", err)
		}
	})
}

// Rows that exist before migration 0013 have no hashes. They stay as they are.
func legacyRows(t *testing.T, pool *pgxpool.Pool, n int) {
	t.Helper()
	for i := 1; i <= n; i++ {
		key := "E00" + string(rune('0'+i))
		if _, err := pool.Exec(context.Background(), `INSERT INTO evidence_ledger (id, investigation_id, entry_key, source, observed, result)
			VALUES ($1, 'inv_1', $2, 'old', $3, 'INFO')`, "led_old"+key, key, "observed "+key); err != nil {
			t.Fatal(err)
		}
	}
}

func snapshot(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	var s string
	if err := pool.QueryRow(context.Background(), `SELECT COALESCE(string_agg(entry_key || '|' || source || '|' || COALESCE(observed, '') || '|' || created_at::text, ';' ORDER BY entry_key), '')
		FROM evidence_ledger WHERE entry_hash IS NULL`).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestLegacyRowsAreMarkedNotRewritten(t *testing.T) {
	pool := seed(t)
	legacyRows(t, pool, 2)
	before := snapshot(t, pool)
	if v := verify(t, pool, nil); v.Status != ledger.StatusLegacyUnchained || v.Legacy != 2 || v.Chained != 0 {
		t.Fatalf("legacy only: %+v", v)
	}

	keys, err := appendTx(t, pool, ledger.Entry{Source: "new1", Result: ledger.Info}, ledger.Entry{Source: "new2", Result: ledger.Info})
	if err != nil || keys[0] != "E003" || keys[1] != "E004" {
		t.Fatalf("keys %v, %v", keys, err)
	}
	v := verify(t, pool, nil)
	if v.Status != ledger.StatusValidWithLegacyPrefix || v.Legacy != 2 || v.Chained != 2 || v.Entries != 4 {
		t.Fatalf("%+v", v)
	}
	if after := snapshot(t, pool); after != before {
		t.Fatalf("legacy rows changed:\n%s\n%s", before, after)
	}
	if got, err := ledger.List(context.Background(), pool, "prj_1", "inv_1"); err != nil || len(got) != 4 || got[0].Source != "old" {
		t.Fatalf("list %+v, %v", got, err)
	}
}

func TestLegacyRowsAreBoundToTheChain(t *testing.T) {
	pool := seed(t)
	legacyRows(t, pool, 2)
	if _, err := appendTx(t, pool, ledger.Entry{Source: "new1", Result: ledger.Info}); err != nil {
		t.Fatal(err)
	}
	tamper(t, pool, `UPDATE evidence_ledger SET observed = 'edited' WHERE entry_key = 'E002'`)
	v := verify(t, pool, nil)
	if v.Status != ledger.StatusBroken || v.Failure == nil || v.Failure.EntryKey != "E003" || !strings.Contains(v.Failure.Reason, "legacy") {
		t.Fatalf("an edited legacy row passed: %+v", v)
	}
}

func TestAnUnhashedRowAfterTheChainStartedIsBroken(t *testing.T) {
	pool := seed(t)
	fiveEntries(t, pool)
	tamper(t, pool, `ALTER TABLE evidence_ledger DROP CONSTRAINT evidence_ledger_chain_pair`,
		`INSERT INTO evidence_ledger (id, investigation_id, entry_key, source, result) VALUES ('led_x', 'inv_1', 'E006', 'injected', 'INFO')`)
	v := verify(t, pool, nil)
	if v.Status != ledger.StatusBroken || v.Failure == nil || v.Failure.EntryKey != "E006" {
		t.Fatalf("%+v", v)
	}
}

func TestHashIsDeterministicAndScopedToTheInvestigation(t *testing.T) {
	e := ledger.Entry{Key: "E001", Source: "s", Observed: "o", Result: ledger.Info}
	a := ledger.ChainHash("inv_1", ledger.Genesis("inv_1"), e)
	if b := ledger.ChainHash("inv_1", ledger.Genesis("inv_1"), e); a != b {
		t.Fatal("the hash is not deterministic")
	}
	if ledger.ChainHash("inv_2", ledger.Genesis("inv_2"), e) == a {
		t.Fatal("two investigations with the same entry share a hash")
	}
	for name, mut := range map[string]func(*ledger.Entry){
		"key": func(e *ledger.Entry) { e.Key = "E002" }, "source": func(e *ledger.Entry) { e.Source = "t" },
		"expected": func(e *ledger.Entry) { e.Expected = "x" }, "observed": func(e *ledger.Entry) { e.Observed = "p" },
		"run": func(e *ledger.Entry) { e.RunID = "run_1" }, "digest": func(e *ledger.Entry) { e.Digest = "sha256:aa" },
		"result": func(e *ledger.Entry) { e.Result = ledger.Fail }, "time": func(e *ledger.Entry) { e.CreatedAt = e.CreatedAt.Add(1) },
	} {
		m := e
		mut(&m)
		if ledger.ChainHash("inv_1", ledger.Genesis("inv_1"), m) == a {
			t.Errorf("changing %s does not change the hash", name)
		}
	}
	if ledger.ChainHash("inv_1", "sha256:"+strings.Repeat("1", 64), e) == a {
		t.Error("the previous hash is not covered")
	}
}
