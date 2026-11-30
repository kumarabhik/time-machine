package trial

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/judge"
)

// DEC-061 (supersedes DEC-049): the investigation cap is 12 minutes. The worker always passes it;
// this is the default for a caller that passes none.
func TestNew_TheDefaultInvestigationCapIsTwelveMinutes(t *testing.T) {
	cfg := Config{Pool: &pgxpool.Pool{}, Agents: &fakeAgents{}, RepoRoot: filepath.Join("..", "..", "..")}
	d, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got := d.cfg.Caps.Investigation; got != 720*time.Second {
		t.Errorf("default investigation cap = %s, want 12m0s (DEC-061)", got)
	}
	cfg.Caps.Investigation = 90 * time.Second
	if d, err = New(cfg); err != nil {
		t.Fatal(err)
	}
	if got := d.cfg.Caps.Investigation; got != 90*time.Second {
		t.Errorf("a passed cap must be kept: %s", got)
	}
}

// A stored hypothesis whose evidence lists are not lists is corrupt data: the stage fails
// permanently before any agent call, instead of sending the Defense a hypothesis with its
// evidence silently dropped (AGENTS.md Rule 6: no ignored error).
func TestDefense_CorruptStoredHypothesisEvidenceFailsPermanently(t *testing.T) {
	for _, col := range []string{"evidence_refs", "contradicting_evidence"} {
		t.Run(col, func(t *testing.T) {
			fx := newFixture(t)
			if _, err := fx.pool.Exec(context.Background(), `UPDATE hypotheses SET `+col+` = '{"not":"a list"}' WHERE id = 'hyp_1'`); err != nil {
				t.Fatal(err)
			}
			err, _ := fx.stage(StageDefense)
			if err == nil || !isPermanent(err) {
				t.Fatalf("error = %v, want a permanent failure", err)
			}
			if n := len(fx.agents.Calls); n != 0 {
				t.Errorf("%d agent calls, want 0", n)
			}
		})
	}
}

// emptySetHash returns an error instead of panicking (AGENTS.md Rule 6: no panic in library code).
func TestEmptySetHash_ReturnsTheHashOfNoRows(t *testing.T) {
	got, err := emptySetHash()
	if err != nil {
		t.Fatal(err)
	}
	want, err := SetHash(nil)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("emptySetHash = %s, want %s", got, want)
	}
}

// recording decodes an agent response's recording for an event payload; a recording that is not
// JSON is an error, never a silent null.
func TestRecording_DecodesOrFails(t *testing.T) {
	if v, err := recording(nil); err != nil || v != nil {
		t.Errorf("no recording = %v, %v; want nil, nil", v, err)
	}
	v, err := recording(json.RawMessage(`{"origin":"hand-authored"}`))
	if err != nil {
		t.Fatal(err)
	}
	if m, ok := v.(map[string]any); !ok || m["origin"] != "hand-authored" {
		t.Errorf("recording = %v", v)
	}
	if _, err := recording(json.RawMessage(`{not json`)); err == nil {
		t.Error("a recording that is not JSON must be an error")
	}
}

// The stored patch's literal warnings feed the verdict document. Corrupt stored warnings fail the
// verify stage permanently before any case runs, instead of a verdict that silently shows none.
func TestVerify_CorruptStoredLiteralWarningsFailPermanently(t *testing.T) {
	fx := newFixture(t)
	fx.toVerify()
	if _, err := fx.pool.Exec(context.Background(), `UPDATE patches SET literal_warnings = '{"not":"a list"}' WHERE attempt_number = 1`); err != nil {
		t.Fatal(err)
	}
	err, _ := fx.stage(StageVerify)
	if err == nil || !isPermanent(err) {
		t.Fatalf("error = %v, want a permanent failure", err)
	}
	if len(fx.runner.Reqs) != 0 {
		t.Error("nothing runs when the stored patch is corrupt")
	}
}

// A stored case whose varies_from_capture is not a boolean is corrupt: rebuilding the frozen set
// fails instead of counting the case as not varied.
func TestValidated_ACorruptVariesFlagIsAnError(t *testing.T) {
	fx := newFixture(t)
	fx.toVerify()
	ctx := context.Background()
	if _, err := fx.pool.Exec(ctx, `UPDATE prosecutor_tests SET case_json = jsonb_set(case_json, '{varies_from_capture}', '"yes"')
		WHERE id = (SELECT id FROM prosecutor_tests WHERE status = 'accepted' ORDER BY case_id LIMIT 1)`); err != nil {
		t.Fatal(err)
	}
	frozen, ok, err := LoadFrozen(ctx, fx.pool, "inv_1")
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	contract, err := judge.ParseContract([]byte(thingsContract))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := frozen.Validated(contract); err == nil {
		t.Error("a non-boolean varies_from_capture must be an error")
	}
}
