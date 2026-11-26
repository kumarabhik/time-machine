package investigation_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/investigation"
)

// upperRedactor marks every value as redacted, so the test can see it ran before storage.
type upperRedactor struct{}

func (upperRedactor) Redact(p map[string]any) (map[string]any, []string) {
	out := map[string]any{}
	var altered []string
	for k := range p {
		out[k] = "<redacted>"
		altered = append(altered, "/"+k)
	}
	return out, altered
}

// waitingInvestigation seeds an investigation in WAITING_FOR_CONTEXT whose manifest v1 is
// missing the auth context and the gateway responses.
func waitingInvestigation(t *testing.T, status string, withManifest bool) (*pgxpool.Pool, *investigation.Starter) {
	t.Helper()
	pool, store := seedIncident(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `INSERT INTO investigations
		(id, incident_id, requested_by, status, mode, llm_mode, pinned_occurrence_id, policy_version, idempotency_key, request_hash)
		VALUES ('inv_w', 'inc_1', 'usr_1', $1, 'reproduce_and_repair', 'replay', 'evt_new', 'v3.1', 'kw', 'h')`, status); err != nil {
		t.Fatal(err)
	}
	if withManifest {
		statusJSON := `{"auth_context":{"status":"MISSING"},"clock":{"status":"CAPTURED"},"payment_gateway_responses":{"status":"MISSING"},"rng_seed":{"status":"INFERRED"},"request_body":{"status":"REDACTED"}}`
		if _, err := pool.Exec(ctx, `INSERT INTO replay_manifests (id, investigation_id, manifest_version, content, content_hash, fidelity, input_status_json)
			VALUES ('man_1', 'inv_w', 1, '{}', 'sha256:`+repeat("d", 64)+`', 'APPROXIMATE', $1)`, statusJSON); err != nil {
			t.Fatal(err)
		}
	}
	return pool, &investigation.Starter{Pool: pool, Store: store, Now: fixedNow, PolicyVersion: "v3.1", LLMMode: "replay", Redactor: upperRedactor{}}
}

func sub(inputs ...investigation.ContextInput) investigation.ContextSubmission {
	return investigation.ContextSubmission{ProjectID: "prj_1", InvestigationID: "inv_w", SubmittedBy: "usr_1", Inputs: inputs}
}

func TestSubmitContextResumesManifestBuild(t *testing.T) {
	pool, st := waitingInvestigation(t, "WAITING_FOR_CONTEXT", true)
	ctx := context.Background()
	if err := st.SubmitContext(ctx, sub(investigation.ContextInput{Name: "auth_context", Value: map[string]any{"role": "customer"}})); err != nil {
		t.Fatal(err)
	}
	v, err := investigation.Get(ctx, pool, "prj_1", "inv_w")
	if err != nil {
		t.Fatal(err)
	}
	if v.Status != "BUILDING_MANIFEST" || v.Version != 2 {
		t.Fatalf("state = %s v%d, want BUILDING_MANIFEST v2", v.Status, v.Version)
	}
	var seq, mv int
	var inputs, redacted []byte
	var approx bool
	if err := pool.QueryRow(ctx, `SELECT sequence, manifest_version, inputs, redacted_fields, proceed_approximate FROM investigation_context WHERE investigation_id = 'inv_w'`).
		Scan(&seq, &mv, &inputs, &redacted, &approx); err != nil {
		t.Fatal(err)
	}
	if seq != 1 || mv != 1 || approx || string(inputs) != `{"auth_context": "<redacted>"}` || string(redacted) != `["/auth_context"]` {
		t.Fatalf("stored context: seq=%d mv=%d approx=%v inputs=%s redacted=%s", seq, mv, approx, inputs, redacted)
	}
	var payload []byte
	if err := pool.QueryRow(ctx, `SELECT payload FROM jobs WHERE investigation_id = 'inv_w' AND job_type = 'build_manifest' AND status = 'QUEUED'`).Scan(&payload); err != nil {
		t.Fatalf("no queued build_manifest job: %v", err)
	}
	var p map[string]int
	if err := json.Unmarshal(payload, &p); err != nil || p["context_sequence"] != 1 || p["answers_manifest_version"] != 1 {
		t.Fatalf("job payload = %s", payload)
	}
}

func TestSubmitContextProceedApproximate(t *testing.T) {
	pool, st := waitingInvestigation(t, "WAITING_FOR_CONTEXT", true)
	ctx := context.Background()
	s := sub()
	s.ProceedApproximate = true
	if err := st.SubmitContext(ctx, s); err != nil {
		t.Fatal(err)
	}
	var allow bool
	var status string
	if err := pool.QueryRow(ctx, `SELECT allow_approximate, status FROM investigations WHERE id = 'inv_w'`).Scan(&allow, &status); err != nil {
		t.Fatal(err)
	}
	if !allow || status != "BUILDING_MANIFEST" {
		t.Fatalf("allow_approximate=%v status=%s", allow, status)
	}
}

func TestSubmitContextRejections(t *testing.T) {
	cases := []struct {
		name         string
		status       string
		withManifest bool
		s            investigation.ContextSubmission
		want         error
	}{
		{"not waiting", "QUEUED", true, sub(investigation.ContextInput{Name: "auth_context", Value: 1}), investigation.ErrNotWaiting},
		{"captured input can't be overwritten", "WAITING_FOR_CONTEXT", true, sub(investigation.ContextInput{Name: "clock", Value: "2020-01-01T00:00:00Z"}), investigation.ErrInputNotAccepted},
		{"redacted input can't be overwritten", "WAITING_FOR_CONTEXT", true, sub(investigation.ContextInput{Name: "request_body", Value: "x"}), investigation.ErrInputNotAccepted},
		{"unknown input", "WAITING_FOR_CONTEXT", true, sub(investigation.ContextInput{Name: "root_password", Value: "x"}), investigation.ErrInputNotAccepted},
		{"duplicate input", "WAITING_FOR_CONTEXT", true, sub(investigation.ContextInput{Name: "rng_seed", Value: 1}, investigation.ContextInput{Name: "rng_seed", Value: 2}), investigation.ErrDuplicateInputName},
		{"empty", "WAITING_FOR_CONTEXT", true, sub(), investigation.ErrEmptySubmission},
		{"no manifest", "WAITING_FOR_CONTEXT", false, sub(investigation.ContextInput{Name: "auth_context", Value: 1}), investigation.ErrNoManifest},
		{"other project", "WAITING_FOR_CONTEXT", true, func() investigation.ContextSubmission {
			s := sub(investigation.ContextInput{Name: "auth_context", Value: 1})
			s.ProjectID = "prj_2"
			return s
		}(), investigation.ErrNotFound},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			pool, st := waitingInvestigation(t, c.status, c.withManifest)
			if err := st.SubmitContext(context.Background(), c.s); !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
			var status string
			var n int
			_ = pool.QueryRow(context.Background(), `SELECT status FROM investigations WHERE id = 'inv_w'`).Scan(&status)
			_ = pool.QueryRow(context.Background(), `SELECT count(*) FROM investigation_context`).Scan(&n)
			if status != c.status || n != 0 {
				t.Fatalf("a rejected submission changed state: status=%s contexts=%d", status, n)
			}
		})
	}
}
