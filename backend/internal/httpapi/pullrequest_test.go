package httpapi_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/api/gen"
	"timemachine/backend/internal/auth"
	"timemachine/backend/internal/github"
	"timemachine/backend/internal/httpapi"
	"timemachine/backend/internal/project"
)

const prPath = "/api/v1/patches/pat_1/pull-request"

func TestCreatePullRequest_HTTP(t *testing.T) {
	var prs *github.PullRequests
	ts := newAPIWith(t, func(s *httpapi.Server) {
		prs = &github.PullRequests{Pool: s.Deployments.Pool, RepoRoot: s.RepoRoot, Regs: s.Regs, Now: time.Now}
		s.PullRequests = prs
	})
	tests := []struct {
		name, token, body string
		status            int
		code              string
	}{
		{"no token", "", `{"dry_run":true}`, 401, "UNAUTHORIZED"},
		{"ingest token", ingestToken, `{"dry_run":true}`, 401, "UNAUTHORIZED"},
		// The bootstrap admin has no explicit create_pr grant (§18.2), so even a dry run is refused.
		{"admin without the grant", adminToken, `{"dry_run":true}`, 403, "FORBIDDEN"},
		{"admin without the grant, default dry run", adminToken, `{}`, 403, "FORBIDDEN"},
		{"dry_run is not a boolean", adminToken, `{"dry_run":"yes"}`, 422, "VALIDATION_FAILED"},
		{"unknown field", adminToken, `{"dry_run":true,"repository":"evil/repo"}`, 422, "VALIDATION_FAILED"},
		{"not JSON", adminToken, `{`, 400, "MALFORMED_JSON"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := call(t, ts, http.MethodPost, prPath, tc.token, []byte(tc.body))
			if r.status != tc.status || r.code() != tc.code {
				t.Fatalf("got %d %v, want %d %s", r.status, r.body, tc.status, tc.code)
			}
		})
	}
	t.Run("patch id over 128 characters", func(t *testing.T) {
		r := call(t, ts, http.MethodPost, "/api/v1/patches/"+strings.Repeat("p", 129)+"/pull-request", adminToken, []byte(`{}`))
		if r.status != 400 {
			t.Fatalf("got %d %v, want 400", r.status, r.body)
		}
	})
	if n := countRows(t, poolFor(t, ts), `SELECT count(*) FROM audit_events WHERE action LIKE 'pull_request.%'`); n != 0 {
		t.Errorf("refused requests wrote %d audit events", n)
	}

	// With the grant (set by access control once it lands, P2-21), the handler reaches the service.
	granted := auth.WithPrincipal(context.Background(), auth.Principal{
		TokenID: "tok_x", ProjectID: project.ProjectID, UserID: "usr_admin", Kind: auth.KindAdmin, Role: auth.RoleAdmin, CanCreatePR: true,
	})
	srv := &httpapi.Server{PullRequests: prs}
	dry := true
	out, err := srv.CreatePullRequest(granted, gen.CreatePullRequestRequestObject{PatchId: "pat_nope", Body: &gen.PullRequestRequest{DryRun: &dry}})
	if err != nil {
		t.Fatal(err)
	}
	if nf, ok := out.(gen.CreatePullRequest404JSONResponse); !ok || nf.Code != "NOT_FOUND" {
		t.Fatalf("unknown patch with the grant = %#v, want 404 NOT_FOUND", out)
	}
	real := false
	out, err = srv.CreatePullRequest(granted, gen.CreatePullRequestRequestObject{PatchId: "pat_nope", Body: &gen.PullRequestRequest{DryRun: &real}})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := out.(gen.CreatePullRequest404JSONResponse); !ok {
		t.Fatalf("a real send of an unknown patch = %#v, want 404 before any configuration check", out)
	}
}

func TestCreatePullRequest_NotWiredIs501(t *testing.T) {
	ts := newAPI(t)
	// Since P2-21 the permission check runs first: give the admin the explicit PR grant (§18.2)
	// so this test still asks what an allowed caller gets when nothing is wired.
	if _, err := poolFor(t, ts).Exec(context.Background(), `UPDATE memberships SET can_create_pr = true WHERE user_id = 'usr_admin'`); err != nil {
		t.Fatal(err)
	}
	r := call(t, ts, http.MethodPost, prPath, adminToken, []byte(`{}`))
	if r.status != 501 || r.code() != "NOT_IMPLEMENTED" {
		t.Fatalf("got %d %v, want 501", r.status, r.body)
	}
	revoke := newAPI(t)
	if r := call(t, revoke, http.MethodPost, prPath, adminToken, []byte(`{}`)); r.status != http.StatusForbidden {
		t.Errorf("without the grant: %d %v, want 403 before anything else", r.status, r.body)
	}
}

func countRows(t *testing.T, pool *pgxpool.Pool, q string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), q).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
