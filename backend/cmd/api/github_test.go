package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGitHubConfig(t *testing.T) {
	get := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

	cfg, err := githubConfig(get(nil))
	if err != nil || cfg != (gitHubConfig{BaseBranch: "main"}) {
		t.Fatalf("defaults = %+v, %v: no secret, no repository, dry runs only", cfg, err)
	}
	cfg, err = githubConfig(get(map[string]string{
		"TM_GITHUB_WEBHOOK_SECRET": "0123456789abcdef", "GITHUB_REPOSITORY": "acme/pay-ments.go",
		"GITHUB_TOKEN": "ghp_x", "GITHUB_BASE_BRANCH": "release/1.2",
	}))
	want := gitHubConfig{WebhookSecret: "0123456789abcdef", Repository: "acme/pay-ments.go", Token: "ghp_x", BaseBranch: "release/1.2"}
	if err != nil || cfg != want {
		t.Fatalf("set = %+v, %v", cfg, err)
	}
	for _, bad := range []map[string]string{
		{"TM_GITHUB_WEBHOOK_SECRET": "short"},                 // 5 characters
		{"TM_GITHUB_WEBHOOK_SECRET": "0123456789abcde"},       // 15, one below the minimum
		{"GITHUB_REPOSITORY": "acme/payments"},                // a repository without a token
		{"GITHUB_TOKEN": "ghp_x"},                             // a token without a repository
		{"GITHUB_REPOSITORY": "acme", "GITHUB_TOKEN": "t"},    // not owner/name
		{"GITHUB_REPOSITORY": "a/b/c", "GITHUB_TOKEN": "t"},   // too many parts
		{"GITHUB_REPOSITORY": "../etc", "GITHUB_TOKEN": "t"},  // path traversal
		{"GITHUB_REPOSITORY": "acme/..", "GITHUB_TOKEN": "t"}, // a dot-only name
		{"GITHUB_REPOSITORY": "ac me/p", "GITHUB_TOKEN": "t"},
		{"GITHUB_REPOSITORY": "-acme/p", "GITHUB_TOKEN": "t"},
		{"GITHUB_REPOSITORY": strings.Repeat("a", 40) + "/p", "GITHUB_TOKEN": "t"}, // owner over 39
		{"GITHUB_BASE_BRANCH": "has space"},
		{"GITHUB_BASE_BRANCH": "a..b"},
	} {
		if _, err := githubConfig(get(bad)); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}

func TestMountWebhook(t *testing.T) {
	tag := func(name string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Header().Set("X-Handler", name) })
	}
	h := mountWebhook(tag("router"), tag("webhook"))
	for _, tc := range []struct{ method, path, want string }{
		{http.MethodPost, "/api/v1/webhooks/github", "webhook"},
		{http.MethodGet, "/api/v1/webhooks/github", "router"},
		{http.MethodPost, "/api/v1/webhooks/github/x", "router"},
		{http.MethodGet, "/api/v1/healthz", "router"},
		{http.MethodPost, "/api/v1/patches/pat_1/pull-request", "router"},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
		if got := rec.Header().Get("X-Handler"); got != tc.want {
			t.Errorf("%s %s went to %q, want %q", tc.method, tc.path, got, tc.want)
		}
	}
}
