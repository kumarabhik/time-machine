package main

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

// gitHubConfig is the GitHub integration's configuration (P2-15, P2-04).
type gitHubConfig struct {
	// WebhookSecret verifies X-Hub-Signature-256. Empty: every delivery is answered 503.
	WebhookSecret string
	// Repository ("owner/name") and Token are needed only for a real pull request. Both or neither.
	Repository string
	Token      string
	BaseBranch string
}

const minWebhookSecret = 16

var (
	ownerRE  = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$`)
	repoRE   = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
	branchRE = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,200}$`)
)

// githubConfig reads TM_GITHUB_WEBHOOK_SECRET, GITHUB_REPOSITORY, GITHUB_TOKEN and
// GITHUB_BASE_BRANCH. A half-made configuration stops the API at startup instead of failing a
// human's request later.
func githubConfig(getenv func(string) string) (gitHubConfig, error) {
	c := gitHubConfig{
		WebhookSecret: getenv("TM_GITHUB_WEBHOOK_SECRET"),
		Repository:    getenv("GITHUB_REPOSITORY"),
		Token:         getenv("GITHUB_TOKEN"),
		BaseBranch:    getenv("GITHUB_BASE_BRANCH"),
	}
	if c.WebhookSecret != "" && len(c.WebhookSecret) < minWebhookSecret {
		return c, fmt.Errorf("TM_GITHUB_WEBHOOK_SECRET must be at least %d characters", minWebhookSecret)
	}
	if (c.Repository == "") != (c.Token == "") {
		return c, errors.New("GITHUB_REPOSITORY and GITHUB_TOKEN must be set together (or neither: dry runs only)")
	}
	if c.Repository != "" {
		owner, name, ok := strings.Cut(c.Repository, "/")
		if !ok || !ownerRE.MatchString(owner) || !repoRE.MatchString(name) || strings.Trim(name, ".") == "" {
			return c, fmt.Errorf("GITHUB_REPOSITORY %q is not owner/name", c.Repository)
		}
	}
	if c.BaseBranch == "" {
		c.BaseBranch = "main"
	}
	if !branchRE.MatchString(c.BaseBranch) || strings.Contains(c.BaseBranch, "..") {
		return c, fmt.Errorf("GITHUB_BASE_BRANCH %q is not a valid branch name", c.BaseBranch)
	}
	return c, nil
}

// mountWebhook serves POST /api/v1/webhooks/github with the webhook handler, ahead of the OpenAPI
// router: the signature covers the raw body, which the router's validator would parse first.
func mountWebhook(router, webhook http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("POST /api/v1/webhooks/github", webhook)
	mux.Handle("/", router)
	return mux
}
