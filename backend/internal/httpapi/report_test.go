package httpapi_test

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"timemachine/backend/internal/ledger"
)

// J08: the report shows the ledger and the dimensions; the certificate appears only once the
// Judge has issued a verdict, copied from that verdict.
func TestReport_LedgerAndCertificate(t *testing.T) {
	ts, id := queuedInvestigation(t)
	pool := poolFor(t, ts)
	ctx := context.Background()
	if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		_, err := ledger.Append(ctx, tx, id,
			ledger.Entry{Source: "historical_commit", Observed: "c1", Result: ledger.Info},
			ledger.Entry{Source: "baseline_observation (MATCHED)", Expected: "HTTP_500_RECOVERED", Observed: "HTTP_500_RECOVERED", Result: ledger.Pass})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	r := call(t, ts, http.MethodGet, "/api/v1/investigations/"+id+"/report", adminToken, nil)
	led, _ := r.body["ledger"].([]any)
	if r.status != 200 || len(led) != 2 || r.body["production_deployment"] != "not performed" || r.body["certificate"] != nil {
		t.Fatalf("report = %d %v", r.status, r.body)
	}
	if e := led[1].(map[string]any); e["id"] != "E002" || e["result"] != "PASS" {
		t.Fatalf("entry %v", e)
	}

	for _, s := range []string{
		`INSERT INTO verification_policies (id, name, version, contract_hash, required_checks) VALUES ('pol_1', 'full', '1', 'sha256:c', '[]')`,
		`INSERT INTO verdicts (id, investigation_id, attempt_number, verdict, policy_id, checks_json, manifest_hash, test_set_hash, document)
		 VALUES ('ver_1', '` + id + `', 1, 'PROVEN', 'pol_1', '{}', 'sha256:m', 'sha256:t',
		 '{"scope":"PROVEN within stated scope: payment-service","certificate":{"verdict":"PROVEN","production_deployment":"not performed"}}')`,
	} {
		if _, err := pool.Exec(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	r = call(t, ts, http.MethodGet, "/api/v1/investigations/"+id+"/report", adminToken, nil)
	cert, _ := r.body["certificate"].(map[string]any)
	if r.status != 200 || cert["verdict"] != "PROVEN" || r.body["scope_statement"] != "PROVEN within stated scope: payment-service" {
		t.Fatalf("report with verdict = %d %v", r.status, r.body)
	}
	if r := call(t, ts, http.MethodGet, "/api/v1/investigations/inv_nope/report", adminToken, nil); r.status != 404 {
		t.Fatalf("unknown = %d", r.status)
	}
}

func TestCertificatePDF(t *testing.T) {
	ts, id := queuedInvestigation(t)
	get := func() (int, []byte) {
		req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/investigations/"+id+"/certificate.pdf", nil)
		req.Header.Set("Authorization", "Bearer "+adminToken)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, b
	}
	if code, b := get(); code != 404 || !strings.Contains(string(b), "NO_CERTIFICATE") {
		t.Fatalf("before a verdict: %d %s", code, b)
	}
	pool := poolFor(t, ts)
	for _, s := range []string{
		`INSERT INTO verification_policies (id, name, version, contract_hash, required_checks) VALUES ('pol_1', 'full', '1', 'sha256:c', '[]')`,
		`INSERT INTO verdicts (id, investigation_id, attempt_number, verdict, policy_id, checks_json, manifest_hash, test_set_hash, document)
		 VALUES ('ver_1', '` + id + `', 1, 'PROVEN', 'pol_1', '{}', 'sha256:m', 'sha256:t', '{"certificate":{"verdict":"PROVEN","hashes":{"manifest":"sha256:m"}}}')`,
	} {
		if _, err := pool.Exec(context.Background(), s); err != nil {
			t.Fatal(err)
		}
	}
	code, b := get()
	if code != 200 || !strings.HasPrefix(string(b), "%PDF-1.4") || !strings.Contains(string(b), "verdict: PROVEN") || !strings.Contains(string(b), "hashes.manifest: sha256:m") {
		t.Fatalf("pdf = %d %q", code, b[:min(len(b), 200)])
	}
}
