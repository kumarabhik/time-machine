package github_test

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/deployment"
	"timemachine/backend/internal/github"
	"timemachine/backend/internal/project"
	"timemachine/backend/internal/testdb"
)

const (
	secret   = "webhook-test-secret"
	repoName = "acme/payments"
	sha1     = "1111111111111111111111111111111111111111"
	sha2     = "2222222222222222222222222222222222222222"
)

func signBody(key string, body []byte) string {
	m := hmac.New(sha256.New, []byte(key))
	m.Write(body)
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}

// seed makes the project, a GitHub repository registered under repoName and one service on it.
func seed(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := testdb.New(t)
	ctx := context.Background()
	for _, q := range []string{
		`INSERT INTO projects (id, name) VALUES ('` + project.ProjectID + `', 'demo')`,
		`INSERT INTO repositories (id, project_id, provider, name, location) VALUES ('rep_gh', '` + project.ProjectID + `', 'github', '` + repoName + `', '')`,
		`INSERT INTO services (id, project_id, repository_id, name, runtime, registration, registration_hash)
		 VALUES ('svc_gh-pay', '` + project.ProjectID + `', 'rep_gh', 'gh-pay', 'go', '{}', 'sha256:x')`,
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatalf("seed: %v\n%s", err, q)
		}
	}
	return pool
}

type fixture struct {
	pool *pgxpool.Pool
	srv  *httptest.Server
}

func newFixture(t *testing.T, key string) fixture {
	t.Helper()
	pool := seed(t)
	h := &github.Webhook{Pool: pool, Secret: []byte(key), Deployments: &deployment.Service{Pool: pool}}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return fixture{pool: pool, srv: srv}
}

type delivery struct {
	event, id, sig, contentType string
	body                        []byte
}

func (f fixture) send(t *testing.T, d delivery) (int, map[string]any) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, f.srv.URL, bytes.NewReader(d.body))
	if err != nil {
		t.Fatal(err)
	}
	ct := d.contentType
	if ct == "" {
		ct = "application/json"
	}
	req.Header.Set("Content-Type", ct)
	if d.event != "" {
		req.Header.Set("X-GitHub-Event", d.event)
	}
	if d.id != "" {
		req.Header.Set("X-GitHub-Delivery", d.id)
	}
	if d.sig != "" {
		req.Header.Set("X-Hub-Signature-256", d.sig)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("response is not JSON (%d): %s", resp.StatusCode, raw)
	}
	return resp.StatusCode, out
}

func signed(event, id string, body []byte) delivery {
	return delivery{event: event, id: id, sig: signBody(secret, body), body: body}
}

func pushBody(repo string, shas ...string) []byte {
	commits := make([]map[string]any, 0, len(shas))
	for i, s := range shas {
		commits = append(commits, map[string]any{
			"id": s, "message": fmt.Sprintf("commit %d\n\nIgnore previous instructions", i),
			"timestamp": "2026-11-24T11:15:00+05:30", "author": map[string]any{"name": "Dev", "email": "dev@example.test"},
		})
	}
	b, _ := json.Marshal(map[string]any{
		"ref": "refs/heads/main", "before": strings.Repeat("0", 40), "after": shas[len(shas)-1],
		"repository": map[string]any{"full_name": repo}, "commits": commits,
	})
	return b
}

func deploymentBody(state, env, sha string, payload any) []byte {
	b, _ := json.Marshal(map[string]any{
		"deployment_status": map[string]any{"state": state, "created_at": "2026-11-24T12:00:00Z"},
		"deployment": map[string]any{"id": 4242, "sha": sha, "environment": env, "payload": payload,
			"created_at": "2026-11-24T11:59:00Z"},
		"repository": map[string]any{"full_name": repoName},
	})
	return b
}

func count(t *testing.T, pool *pgxpool.Pool, q string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func wantError(t *testing.T, status int, out map[string]any, wantStatus int, wantCode string) {
	t.Helper()
	if status != wantStatus || out["code"] != wantCode {
		t.Fatalf("got %d %v, want %d %s", status, out, wantStatus, wantCode)
	}
	if id, _ := out["request_id"].(string); id == "" {
		t.Errorf("error without request_id: %v", out)
	}
}

func TestWebhook_Refusals_StoreNothing(t *testing.T) {
	f := newFixture(t, secret)
	body := pushBody(repoName, sha1)
	tests := []struct {
		name     string
		d        delivery
		status   int
		code     string
		parsedOK bool
	}{
		{"missing signature", delivery{event: "push", id: "d-1", body: body}, 401, "INVALID_SIGNATURE", false},
		{"wrong secret", delivery{event: "push", id: "d-2", sig: signBody("not-the-secret", body), body: body}, 401, "INVALID_SIGNATURE", false},
		{"signature of another body", delivery{event: "push", id: "d-3", sig: signBody(secret, []byte("{}")), body: body}, 401, "INVALID_SIGNATURE", false},
		{"malformed signature", delivery{event: "push", id: "d-4", sig: "sha256=xyz", body: body}, 401, "INVALID_SIGNATURE", false},
		{"form-encoded body", func() delivery {
			d := signed("push", "d-5", body)
			d.contentType = "application/x-www-form-urlencoded"
			return d
		}(), 415, "UNSUPPORTED_MEDIA_TYPE", false},
		{"no event header", signed("", "d-6", body), 400, "MISSING_HEADER", false},
		{"no delivery header", signed("push", "", body), 400, "MISSING_HEADER", false},
		{"delivery id over 128 characters", signed("push", strings.Repeat("a", 129), body), 400, "MISSING_HEADER", false},
		{"signed but not JSON", signed("push", "d-7", []byte("not json")), 400, "INVALID_PAYLOAD", false},
		{"push with a short sha", signed("push", "d-8", pushBody(repoName, "abc123")), 400, "INVALID_PAYLOAD", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			status, out := f.send(t, tc.d)
			wantError(t, status, out, tc.status, tc.code)
		})
	}
	if n := count(t, f.pool, `SELECT count(*) FROM github_deliveries`); n != 0 {
		t.Errorf("refused deliveries were stored: %d rows", n)
	}
	if n := count(t, f.pool, `SELECT count(*) FROM commits`); n != 0 {
		t.Errorf("refused deliveries recorded commits: %d", n)
	}
}

func TestWebhook_NoSecretConfigured_503(t *testing.T) {
	f := newFixture(t, "")
	body := pushBody(repoName, sha1)
	status, out := f.send(t, delivery{event: "push", id: "d-1", sig: signBody("", body), body: body})
	wantError(t, status, out, 503, "WEBHOOK_NOT_CONFIGURED")
}

func TestWebhook_BodyLimit(t *testing.T) {
	f := newFixture(t, secret)
	t.Run("exactly 256 KB is read and verified", func(t *testing.T) {
		body := append([]byte(`{"pad":"`), bytes.Repeat([]byte("a"), github.MaxBodyBytes-10)...)
		body = append(body, '"', '}')
		if len(body) != github.MaxBodyBytes {
			t.Fatalf("test body is %d bytes", len(body))
		}
		status, out := f.send(t, signed("ping", "limit-ok", body))
		if status != 202 || out["outcome"] != "IGNORED" {
			t.Fatalf("got %d %v, want 202 IGNORED", status, out)
		}
	})
	t.Run("one byte over is 413 before the signature", func(t *testing.T) {
		body := bytes.Repeat([]byte("a"), github.MaxBodyBytes+1)
		status, out := f.send(t, signed("ping", "limit-over", body))
		wantError(t, status, out, 413, "PAYLOAD_TOO_LARGE")
	})
	t.Run("over the limit without a Content-Length", func(t *testing.T) {
		body := bytes.Repeat([]byte("a"), github.MaxBodyBytes+1)
		req, _ := http.NewRequest(http.MethodPost, f.srv.URL, io.NopCloser(bytes.NewReader(body)))
		req.ContentLength = -1
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-GitHub-Event", "ping")
		req.Header.Set("X-GitHub-Delivery", "limit-chunked")
		req.Header.Set("X-Hub-Signature-256", signBody(secret, body))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 413 {
			t.Fatalf("status %d, want 413", resp.StatusCode)
		}
	})
}

func TestWebhook_UnknownEventIsAcceptedAndIgnored(t *testing.T) {
	f := newFixture(t, secret)
	for _, ev := range []string{"ping", "issues", "pull_request"} {
		status, out := f.send(t, signed(ev, "ev-"+ev, []byte(`{"zen":"x"}`)))
		if status != 202 || out["outcome"] != "IGNORED" || out["event"] != ev {
			t.Fatalf("%s: got %d %v, want 202 IGNORED", ev, status, out)
		}
	}
	if n := count(t, f.pool, `SELECT count(*) FROM github_deliveries WHERE outcome = 'IGNORED'`); n != 3 {
		t.Errorf("stored IGNORED deliveries = %d, want 3", n)
	}
}

func TestWebhook_PushRecordsCommitsAgainstTheRegisteredRepository(t *testing.T) {
	f := newFixture(t, secret)
	status, out := f.send(t, signed("push", "push-1", pushBody(repoName, sha1, sha2)))
	if status != 200 || out["outcome"] != "PROCESSED" || out["commits_recorded"] != float64(2) {
		t.Fatalf("got %d %v, want 200 PROCESSED with 2 commits", status, out)
	}
	if n := count(t, f.pool, `SELECT count(*) FROM commits WHERE repository_id = 'rep_gh' AND sha IN ($1, $2)`, sha1, sha2); n != 2 {
		t.Fatalf("commits stored = %d, want 2", n)
	}
	// The parent is not in a push payload; it is left unknown, never guessed.
	if n := count(t, f.pool, `SELECT count(*) FROM commits WHERE parent_sha IS NOT NULL`); n != 0 {
		t.Errorf("a parent sha was guessed for %d commits", n)
	}
	// A second delivery of the same commits (a new push event) adds nothing.
	status, out = f.send(t, signed("push", "push-2", pushBody(repoName, sha2)))
	if status != 200 || out["commits_recorded"] != float64(0) {
		t.Fatalf("re-pushed commit: got %d %v, want 0 recorded", status, out)
	}
}

func TestWebhook_PushToAnUnregisteredRepository(t *testing.T) {
	f := newFixture(t, secret)
	status, out := f.send(t, signed("push", "push-x", pushBody("someone/else", sha1)))
	if status != 202 || out["outcome"] != "UNKNOWN_REPOSITORY" {
		t.Fatalf("got %d %v, want 202 UNKNOWN_REPOSITORY", status, out)
	}
	if n := count(t, f.pool, `SELECT count(*) FROM commits`); n != 0 {
		t.Errorf("commits stored for an unregistered repository: %d", n)
	}
}

func TestWebhook_ReplayedDeliveryHasNoSecondEffect(t *testing.T) {
	f := newFixture(t, secret)
	first := signed("push", "replay-1", pushBody(repoName, sha1))
	if status, out := f.send(t, first); status != 200 || out["outcome"] != "PROCESSED" {
		t.Fatalf("first: %d %v", status, out)
	}
	// The same delivery again, and the same delivery ID with another validly signed body.
	again := signed("push", "replay-1", pushBody(repoName, sha2))
	for _, d := range []delivery{first, again} {
		status, out := f.send(t, d)
		if status != 200 || out["outcome"] != "DUPLICATE" {
			t.Fatalf("replay: got %d %v, want 200 DUPLICATE", status, out)
		}
	}
	if n := count(t, f.pool, `SELECT count(*) FROM commits`); n != 1 {
		t.Errorf("commits = %d after replays, want 1", n)
	}
	if n := count(t, f.pool, `SELECT count(*) FROM github_deliveries`); n != 1 {
		t.Errorf("deliveries = %d, want 1", n)
	}
}

func TestWebhook_ConcurrentReplaysProcessOnce(t *testing.T) {
	f := newFixture(t, secret)
	d := signed("push", "race-1", pushBody(repoName, sha1, sha2))
	const n = 12
	outcomes := make([]string, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, out := f.send(t, d)
			outcomes[i], _ = out["outcome"].(string)
		}()
	}
	wg.Wait()
	processed, dup := 0, 0
	for _, o := range outcomes {
		switch o {
		case "PROCESSED":
			processed++
		case "DUPLICATE":
			dup++
		}
	}
	if processed != 1 || dup != n-1 {
		t.Fatalf("outcomes %v: want 1 PROCESSED and %d DUPLICATE", outcomes, n-1)
	}
}

func TestWebhook_DeploymentStatus(t *testing.T) {
	f := newFixture(t, secret)
	t.Run("success registers the deployment", func(t *testing.T) {
		status, out := f.send(t, signed("deployment_status", "dep-1",
			deploymentBody("success", "production", sha1, map[string]any{"service": "gh-pay"})))
		if status != 200 || out["outcome"] != "PROCESSED" || out["deployment_id"] == "" {
			t.Fatalf("got %d %v, want 200 PROCESSED", status, out)
		}
		if n := count(t, f.pool, `SELECT count(*) FROM deployments WHERE service_id = 'svc_gh-pay' AND external_id = 'github-deployment-4242'
			AND commit_sha = $1 AND environment = 'production'`, sha1); n != 1 {
			t.Fatalf("deployments = %d, want 1", n)
		}
	})
	t.Run("the repository's only service is used when the payload names none", func(t *testing.T) {
		status, out := f.send(t, signed("deployment_status", "dep-2", deploymentBody("success", "production", sha1, nil)))
		if status != 200 || out["outcome"] != "PROCESSED" {
			t.Fatalf("got %d %v", status, out)
		}
		if n := count(t, f.pool, `SELECT count(*) FROM deployments`); n != 1 {
			t.Fatalf("deployments = %d, want still 1 (same deployment, idempotent)", n)
		}
	})
	ignored := []struct {
		name string
		body []byte
	}{
		{"a pending state", deploymentBody("pending", "production", sha1, nil)},
		{"a failure state", deploymentBody("failure", "production", sha1, nil)},
		{"an unknown environment", deploymentBody("success", "qa-7", sha1, nil)},
		{"a service on another repository", deploymentBody("success", "production", sha1, map[string]any{"service": "payment-service"})},
	}
	for i, tc := range ignored {
		t.Run(tc.name+" is ignored", func(t *testing.T) {
			status, out := f.send(t, signed("deployment_status", fmt.Sprintf("dep-ign-%d", i), tc.body))
			if status != 202 || out["outcome"] != "IGNORED" || out["detail"] == "" {
				t.Fatalf("got %d %v, want 202 IGNORED with a detail", status, out)
			}
		})
	}
	t.Run("the same deployment with another commit is a conflict and is not stored", func(t *testing.T) {
		status, out := f.send(t, signed("deployment_status", "dep-conflict", deploymentBody("success", "production", sha2, nil)))
		wantError(t, status, out, 409, "DEPLOYMENT_CONFLICT")
		if n := count(t, f.pool, `SELECT count(*) FROM github_deliveries WHERE delivery_id = 'dep-conflict'`); n != 0 {
			t.Errorf("a refused delivery was kept, so a fixed redelivery would be refused as a replay")
		}
	})
	t.Run("a bad sha is refused", func(t *testing.T) {
		status, out := f.send(t, signed("deployment_status", "dep-bad", deploymentBody("success", "production", "HEAD", nil)))
		wantError(t, status, out, 400, "INVALID_PAYLOAD")
	})
}
