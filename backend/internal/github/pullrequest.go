package github

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/auth"
	"timemachine/backend/internal/ledger"
	"timemachine/backend/internal/patch"
	"timemachine/backend/internal/project"
	"timemachine/backend/internal/storage"
)

// Pull request errors. Every one of them is returned before anything is written, except
// ErrGitHub, which is recorded as a FAILED send.
var (
	ErrForbidden     = errors.New("github: creating a pull request needs the create_pr permission (§18.2)")
	ErrNotFound      = errors.New("github: no such patch in this project")
	ErrNotProven     = errors.New("github: only a patch the Judge judged PROVEN, with a certificate, can become a pull request")
	ErrPatchMismatch = errors.New("github: the stored patch no longer re-applies to its base commit with the same tree hash")
	ErrNotConfigured = errors.New("github: a real pull request needs GITHUB_TOKEN and GITHUB_REPOSITORY on the API")
	ErrAlreadySent   = errors.New("github: a pull request for this patch was already sent or is being sent")
	ErrGitHub        = errors.New("github: GitHub refused or failed the request")
)

// PullRequests builds human-approved pull requests for PROVEN patches (P2-04, FR16). A dry run
// (the default) returns the exact branch, commit and body and contacts nothing.
type PullRequests struct {
	Pool     *pgxpool.Pool
	RepoRoot string
	Regs     []project.Registration
	// Repository ("owner/name"), Token and Client are needed only to send. Empty: dry runs only.
	Repository string
	BaseBranch string // the pull request's base; "main" when empty
	Token      string
	Client     *Client
	Now        func() time.Time
}

// Plan is the contract's PullRequestPlan.
type Plan struct {
	ID              string
	PatchID         string
	InvestigationID string
	DryRun          bool
	Sent            bool
	Repository      *string
	BaseCommit      string
	BaseBranch      string
	Branch          string
	Title           string
	Body            string
	Commit          Commit
	Approval        Approval
	Number          *int
	URL             *string
}

// Commit is what the pull request's single commit contains.
type Commit struct {
	Message  string
	TreeHash string
	Files    []File
}

// File is one changed file, with its full new content.
type File struct {
	Path    string
	SHA256  string
	Content string
	Mode    string // git mode of the file in the base commit
}

// Approval records who asked for the pull request and where that is recorded.
type Approval struct {
	ApprovedBy   string
	ApprovedAt   time.Time
	AuditEventID string
	LedgerEntry  string
}

type stored struct {
	investigationID, baseCommit, treeHash, service, scope string
	attempt                                               int
	edits                                                 []patch.Edit
	cert                                                  certificate
}

type certificate struct {
	Verdict              string             `json:"verdict"`
	Scope                string             `json:"scope"`
	BaselineMatch        string             `json:"baseline_match"`
	Fidelity             string             `json:"fidelity"`
	CausalConfidence     string             `json:"causal_confidence"`
	ProductionDeployment string             `json:"production_deployment"`
	Hashes               map[string]*string `json:"hashes"`
	IssuedAt             string             `json:"issued_at"`
	RepeatPolicy         *struct {
		Statement string `json:"statement"`
	} `json:"repeat_policy"`
}

// Request records a human's approval of a pull request for a PROVEN patch and returns its plan.
// With dryRun false it also sends it, once per patch.
func (s *PullRequests) Request(ctx context.Context, p auth.Principal, patchID string, dryRun bool) (Plan, error) {
	if !auth.Can(p, auth.PermCreatePR) || p.UserID == "" {
		return Plan{}, ErrForbidden
	}
	st, err := s.load(ctx, p.ProjectID, patchID)
	if err != nil {
		return Plan{}, err
	}
	files, err := s.reapply(ctx, st)
	if err != nil {
		return Plan{}, err
	}
	if !dryRun && (s.Repository == "" || s.Token == "" || s.Client == nil) {
		return Plan{}, ErrNotConfigured
	}

	plan := s.plan(st, patchID, files, p.UserID, dryRun)
	bodySum := sha256.Sum256([]byte(plan.Body))
	bodyHash := hex.EncodeToString(bodySum[:])
	action, status, verb := "pull_request.dry_run", "DRY_RUN", "dry run"
	if !dryRun {
		action, status, verb = "pull_request.send", "SENDING", "send"
	}
	plan.ID = storage.NewID("prq")
	plan.Approval.AuditEventID = storage.NewID("aud")
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		meta, err := json.Marshal(map[string]any{
			"dry_run": dryRun, "repository": s.Repository, "branch": plan.Branch, "base_commit": plan.BaseCommit,
			"tree_hash": plan.Commit.TreeHash, "body_sha256": bodyHash, "investigation_id": st.investigationID,
		})
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO audit_events (id, project_id, actor_id, action, resource_type, resource_id, metadata, occurred_at)
			VALUES ($1, $2, $3, $4, 'patch', $5, $6, $7)`,
			plan.Approval.AuditEventID, p.ProjectID, p.UserID, action, patchID, meta, plan.Approval.ApprovedAt); err != nil {
			return fmt.Errorf("github: audit event: %w", err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO pull_requests (id, project_id, investigation_id, patch_id, requested_by, dry_run, status,
			repository, base_commit, branch, tree_hash, body_sha256, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, NULLIF($8, ''), $9, $10, $11, $12, $13)`,
			plan.ID, p.ProjectID, st.investigationID, patchID, p.UserID, dryRun, status, s.Repository,
			plan.BaseCommit, plan.Branch, plan.Commit.TreeHash, bodyHash, plan.Approval.ApprovedAt); err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				return ErrAlreadySent
			}
			return fmt.Errorf("github: pull request row: %w", err)
		}
		keys, err := ledger.Append(ctx, tx, st.investigationID, ledger.Entry{
			Source:   "pull_request",
			Expected: "a human-approved pull request for the PROVEN patch " + patchID,
			Observed: fmt.Sprintf("%s approved by %s: branch %s at base %s, tree %s", verb, p.UserID, plan.Branch, plan.BaseCommit, plan.Commit.TreeHash),
			Digest:   "sha256:" + bodyHash,
			Result:   ledger.Info,
		})
		if err != nil {
			return err
		}
		plan.Approval.LedgerEntry = keys[0]
		return nil
	})
	if err != nil {
		return Plan{}, err
	}
	if dryRun {
		return plan, nil
	}
	return s.send(ctx, plan)
}

func (s *PullRequests) send(ctx context.Context, plan Plan) (Plan, error) {
	number, url, sendErr := s.Client.Create(ctx, s.Token, s.Repository, plan)
	bg := context.WithoutCancel(ctx)
	if sendErr != nil {
		if _, err := s.Pool.Exec(bg, `UPDATE pull_requests SET status = 'FAILED', error = $2 WHERE id = $1`, plan.ID, sendErr.Error()); err != nil {
			return Plan{}, errors.Join(fmt.Errorf("%w: %w", ErrGitHub, sendErr), fmt.Errorf("github: record failure: %w", err))
		}
		return Plan{}, fmt.Errorf("%w: %w", ErrGitHub, sendErr)
	}
	if _, err := s.Pool.Exec(bg, `UPDATE pull_requests SET status = 'SENT', number = $2, url = $3 WHERE id = $1`, plan.ID, number, url); err != nil {
		return Plan{}, fmt.Errorf("github: pull request %d was sent but not recorded: %w", number, err)
	}
	plan.Sent, plan.Number, plan.URL = true, &number, &url
	return plan, nil
}

// load reads the patch, its verdict and the certificate, within the caller's project.
func (s *PullRequests) load(ctx context.Context, projectID, patchID string) (stored, error) {
	var st stored
	var status string
	var verdict, verdictPatch, scope *string
	var edits, cert []byte
	err := s.Pool.QueryRow(ctx, `SELECT p.investigation_id, p.attempt_number, p.status, p.base_commit, p.edits, COALESCE(p.tree_hash, ''), svc.name,
			v.verdict, v.patch_id, v.document->'certificate', v.document->>'scope'
		FROM patches p
		JOIN investigations i ON i.id = p.investigation_id
		JOIN incidents inc ON inc.id = i.incident_id
		JOIN services svc ON svc.id = inc.service_id
		LEFT JOIN verdicts v ON v.investigation_id = p.investigation_id AND v.attempt_number = p.attempt_number
		WHERE p.id = $1 AND inc.project_id = $2`, patchID, projectID).
		Scan(&st.investigationID, &st.attempt, &status, &st.baseCommit, &edits, &st.treeHash, &st.service,
			&verdict, &verdictPatch, &cert, &scope)
	if errors.Is(err, pgx.ErrNoRows) {
		return st, ErrNotFound
	}
	if err != nil {
		return st, fmt.Errorf("github: load patch: %w", err)
	}
	if status != "VERIFIED" || verdict == nil || *verdict != "PROVEN" || verdictPatch == nil || *verdictPatch != patchID {
		return st, ErrNotProven
	}
	if len(cert) == 0 || string(cert) == "null" {
		return st, fmt.Errorf("%w (the verdict has no certificate)", ErrNotProven)
	}
	if err := json.Unmarshal(cert, &st.cert); err != nil || st.cert.Verdict != "PROVEN" {
		return st, fmt.Errorf("%w (the certificate is not a PROVEN certificate)", ErrNotProven)
	}
	if scope != nil {
		st.scope = *scope
	}
	if st.cert.Scope != "" {
		st.scope = st.cert.Scope
	}
	if err := json.Unmarshal(edits, &st.edits); err != nil {
		return st, fmt.Errorf("github: patch edits: %w", err)
	}
	return st, nil
}

// reapply applies the stored edits to the base commit again with the patch applier and returns
// the changed files. The result must have the tree hash the Judge verified, or nothing is shown.
func (s *PullRequests) reapply(ctx context.Context, st stored) ([]File, error) {
	var content []byte
	err := s.Pool.QueryRow(ctx, `SELECT content FROM replay_manifests WHERE investigation_id = $1 ORDER BY manifest_version DESC LIMIT 1`,
		st.investigationID).Scan(&content)
	if err != nil {
		return nil, fmt.Errorf("github: load manifest: %w", err)
	}
	var m struct {
		Source struct {
			CommitSHA     string   `json:"commit_sha"`
			EditablePaths []string `json:"editable_paths"`
		} `json:"source"`
	}
	if err := json.Unmarshal(content, &m); err != nil {
		return nil, fmt.Errorf("github: manifest: %w", err)
	}
	if m.Source.CommitSHA != st.baseCommit {
		return nil, fmt.Errorf("%w (base %s, manifest commit %s)", ErrPatchMismatch, st.baseCommit, m.Source.CommitSHA)
	}
	idx := slices.IndexFunc(s.Regs, func(r project.Registration) bool { return r.Service == st.service })
	if idx < 0 {
		return nil, fmt.Errorf("github: no registration for service %q", st.service)
	}
	reg := s.Regs[idx]
	repo := filepath.Join(s.RepoRoot, filepath.FromSlash(reg.Repository.LocalPath))
	base, err := patch.FromRepository(ctx, repo, st.baseCommit)
	if err != nil {
		return nil, fmt.Errorf("github: read base commit: %w", err)
	}
	res, err := patch.Apply(ctx, st.baseCommit, patch.Policy{Editable: m.Source.EditablePaths, AlwaysBlocked: reg.AlwaysBlocked}, base, st.edits, nil)
	if err != nil {
		return nil, fmt.Errorf("github: re-apply patch: %w", err)
	}
	if len(res.Violations) > 0 {
		return nil, fmt.Errorf("%w (%s)", ErrPatchMismatch, strings.Join(res.Violations, "; "))
	}
	if st.treeHash == "" || res.TreeHash != st.treeHash {
		return nil, fmt.Errorf("%w (stored %q, re-applied %q)", ErrPatchMismatch, st.treeHash, res.TreeHash)
	}
	files := make([]File, 0, len(res.Overlay))
	for path, b := range res.Overlay {
		mode, _ := base.Stat(path)
		sum := sha256.Sum256(b)
		files = append(files, File{Path: path, SHA256: hex.EncodeToString(sum[:]), Content: string(b), Mode: mode})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, nil
}

func (s *PullRequests) plan(st stored, patchID string, files []File, approver string, dryRun bool) Plan {
	baseBranch := s.BaseBranch
	if baseBranch == "" {
		baseBranch = "main"
	}
	var repo *string
	if s.Repository != "" {
		r := s.Repository
		repo = &r
	}
	plan := Plan{
		PatchID: patchID, InvestigationID: st.investigationID, DryRun: dryRun, Repository: repo,
		BaseCommit: st.baseCommit, BaseBranch: baseBranch, Branch: "timemachine/" + patchID,
		Title:    fmt.Sprintf("fix(%s): patch PROVEN by Time Machine (%s, attempt %d)", st.service, st.investigationID, st.attempt),
		Approval: Approval{ApprovedBy: approver, ApprovedAt: s.Now().UTC()},
	}
	plan.Commit = Commit{
		Message: fmt.Sprintf("fix(%s): patch %s, PROVEN in investigation %s\n\nVerified by the deterministic Judge: %s\nTree hash: %s\n",
			st.service, patchID, st.investigationID, st.scope, st.treeHash),
		TreeHash: st.treeHash,
		Files:    files,
	}
	plan.Body = body(st, patchID, files, approver)
	return plan
}

// body is the pull request description, built only from the certificate and the patch. It is the
// same for the same patch and approver.
func body(st stored, patchID string, files []File, approver string) string {
	c := st.cert
	var b strings.Builder
	fmt.Fprintf(&b, "## Time Machine: PROVEN patch for %s\n\n", st.service)
	fmt.Fprintf(&b, "**Verdict:** %s, issued by the deterministic Judge, not an AI.\n\n", c.Verdict)
	fmt.Fprintf(&b, "**Scope:** %s\n\n", st.scope)
	fmt.Fprintf(&b, "| | |\n|---|---|\n")
	fmt.Fprintf(&b, "| Investigation | `%s` |\n| Patch | `%s` (attempt %d) |\n| Base commit | `%s` |\n| Tree hash | `%s` |\n",
		st.investigationID, patchID, st.attempt, st.baseCommit, st.treeHash)
	fmt.Fprintf(&b, "| Baseline | %s |\n| Replay fidelity | %s |\n| Causal confidence | %s |\n| Certificate issued | %s |\n\n",
		orNone(c.BaselineMatch), orNone(c.Fidelity), orNone(c.CausalConfidence), orNone(c.IssuedAt))
	if c.RepeatPolicy != nil && c.RepeatPolicy.Statement != "" {
		fmt.Fprintf(&b, "**Repeat policy:** %s\n\n", c.RepeatPolicy.Statement)
	}
	b.WriteString("### Evidence hashes (from the certificate)\n\n| Artifact | Hash |\n|---|---|\n")
	keys := make([]string, 0, len(c.Hashes))
	for k := range c.Hashes {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := "none"
		if c.Hashes[k] != nil {
			v = "`" + *c.Hashes[k] + "`"
		}
		fmt.Fprintf(&b, "| %s | %s |\n", k, v)
	}
	b.WriteString("\n### Files changed\n\n")
	for _, f := range files {
		fmt.Fprintf(&b, "- `%s` (sha256 `%s`)\n", f.Path, f.SHA256)
	}
	fmt.Fprintf(&b, "\n**Not deployed to production.** The certificate records the production deployment as %q.\n\n", orNone(c.ProductionDeployment))
	fmt.Fprintf(&b, "Requested by `%s`. A human reviews and merges this pull request; Time Machine never merges.\n", approver)
	return b.String()
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}
