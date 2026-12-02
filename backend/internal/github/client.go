package github

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// DefaultAPI is GitHub's REST API.
const DefaultAPI = "https://api.github.com"

// Client sends a pull request through GitHub's REST API (git data and pulls endpoints). It is
// used only for a real send; tests point BaseURL at a fake server.
type Client struct {
	BaseURL string       // DefaultAPI when empty
	HTTP    *http.Client // a client with a 30 s timeout when nil
}

// Create makes one commit with the plan's files on top of its base commit, a branch at it, and a
// pull request from that branch. It returns the pull request's number and URL.
func (c *Client) Create(ctx context.Context, token, repo string, plan Plan) (int, string, error) {
	var base struct {
		Tree struct {
			SHA string `json:"sha"`
		} `json:"tree"`
	}
	if err := c.do(ctx, token, http.MethodGet, "/repos/"+repo+"/git/commits/"+plan.BaseCommit, nil, &base); err != nil {
		return 0, "", fmt.Errorf("read base commit: %w", err)
	}
	type entry struct {
		Path string `json:"path"`
		Mode string `json:"mode"`
		Type string `json:"type"`
		SHA  string `json:"sha"`
	}
	tree := make([]entry, 0, len(plan.Commit.Files))
	for _, f := range plan.Commit.Files {
		var blob struct {
			SHA string `json:"sha"`
		}
		in := map[string]string{"content": base64.StdEncoding.EncodeToString([]byte(f.Content)), "encoding": "base64"}
		if err := c.do(ctx, token, http.MethodPost, "/repos/"+repo+"/git/blobs", in, &blob); err != nil {
			return 0, "", fmt.Errorf("blob %s: %w", f.Path, err)
		}
		mode := f.Mode
		if mode == "" {
			mode = "100644"
		}
		tree = append(tree, entry{Path: f.Path, Mode: mode, Type: "blob", SHA: blob.SHA})
	}
	var newTree, commit struct {
		SHA string `json:"sha"`
	}
	if err := c.do(ctx, token, http.MethodPost, "/repos/"+repo+"/git/trees",
		map[string]any{"base_tree": base.Tree.SHA, "tree": tree}, &newTree); err != nil {
		return 0, "", fmt.Errorf("tree: %w", err)
	}
	if err := c.do(ctx, token, http.MethodPost, "/repos/"+repo+"/git/commits",
		map[string]any{"message": plan.Commit.Message, "tree": newTree.SHA, "parents": []string{plan.BaseCommit}}, &commit); err != nil {
		return 0, "", fmt.Errorf("commit: %w", err)
	}
	if err := c.do(ctx, token, http.MethodPost, "/repos/"+repo+"/git/refs",
		map[string]string{"ref": "refs/heads/" + plan.Branch, "sha": commit.SHA}, nil); err != nil {
		return 0, "", fmt.Errorf("branch: %w", err)
	}
	var pr struct {
		Number  int    `json:"number"`
		HTMLURL string `json:"html_url"`
	}
	if err := c.do(ctx, token, http.MethodPost, "/repos/"+repo+"/pulls",
		map[string]any{"title": plan.Title, "head": plan.Branch, "base": plan.BaseBranch, "body": plan.Body}, &pr); err != nil {
		return 0, "", fmt.Errorf("pull request: %w", err)
	}
	if pr.Number < 1 || pr.HTMLURL == "" {
		return 0, "", fmt.Errorf("pull request: GitHub answered without a number or URL")
	}
	return pr.Number, pr.HTMLURL, nil
}

func (c *Client) do(ctx context.Context, token, method, path string, in, out any) error {
	base := c.BaseURL
	if base == "" {
		base = DefaultAPI
	}
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(base, "/")+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		var msg struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(raw, &msg)
		return fmt.Errorf("%s %s: HTTP %d %s", method, path, resp.StatusCode, msg.Message)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("%s %s: response: %w", method, path, err)
		}
	}
	return nil
}
