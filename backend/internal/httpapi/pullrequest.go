package httpapi

import (
	"context"
	"errors"

	"timemachine/backend/internal/api/gen"
	"timemachine/backend/internal/auth"
	"timemachine/backend/internal/github"
)

// CreatePullRequest is POST /patches/{patchId}/pull-request (P2-04, FR16, §18.2): a human-approved
// pull request for a PROVEN patch. Dry run unless the body says dry_run false.
func (s *Server) CreatePullRequest(ctx context.Context, req gen.CreatePullRequestRequestObject) (gen.CreatePullRequestResponseObject, error) {
	if s.PullRequests == nil {
		return nil, ErrNotImplemented
	}
	dryRun := true
	if req.Body != nil && req.Body.DryRun != nil {
		dryRun = *req.Body.DryRun
	}
	p, _ := auth.FromContext(ctx)
	plan, err := s.PullRequests.Request(ctx, p, req.PatchId, dryRun)
	conflict := func(code string) (gen.CreatePullRequestResponseObject, error) {
		return gen.CreatePullRequest409JSONResponse{ConflictJSONResponse: gen.ConflictJSONResponse(errBody(ctx, code, err.Error()))}, nil
	}
	switch {
	case errors.Is(err, github.ErrForbidden):
		return gen.CreatePullRequest403JSONResponse{ForbiddenJSONResponse: gen.ForbiddenJSONResponse(errBody(ctx, "FORBIDDEN", err.Error()))}, nil
	case errors.Is(err, github.ErrNotFound):
		return gen.CreatePullRequest404JSONResponse{NotFoundJSONResponse: gen.NotFoundJSONResponse(errBody(ctx, "NOT_FOUND", err.Error()))}, nil
	case errors.Is(err, github.ErrNotProven):
		return conflict("NOT_PROVEN")
	case errors.Is(err, github.ErrPatchMismatch):
		return conflict("PATCH_MISMATCH")
	case errors.Is(err, github.ErrNotConfigured):
		return conflict("GITHUB_NOT_CONFIGURED")
	case errors.Is(err, github.ErrAlreadySent):
		return conflict("PULL_REQUEST_ALREADY_SENT")
	case errors.Is(err, github.ErrGitHub):
		return gen.CreatePullRequest502JSONResponse(errBody(ctx, "GITHUB_ERROR", err.Error())), nil
	case err != nil:
		return nil, err
	}
	return gen.CreatePullRequest200JSONResponse(toPlan(plan)), nil
}

func toPlan(p github.Plan) gen.PullRequestPlan {
	out := gen.PullRequestPlan{
		Id: p.ID, PatchId: p.PatchID, InvestigationId: p.InvestigationID, DryRun: p.DryRun, Sent: p.Sent,
		Repository: p.Repository, BaseCommit: p.BaseCommit, BaseBranch: p.BaseBranch, Branch: p.Branch,
		Title: p.Title, Body: p.Body, Number: p.Number, Url: p.URL,
	}
	out.Commit.Message, out.Commit.TreeHash = p.Commit.Message, p.Commit.TreeHash
	for _, f := range p.Commit.Files {
		out.Commit.Files = append(out.Commit.Files, struct {
			Content string `json:"content"`
			Path    string `json:"path"`
			Sha256  string `json:"sha256"`
		}{Content: f.Content, Path: f.Path, Sha256: f.SHA256})
	}
	out.Approval.ApprovedBy, out.Approval.ApprovedAt = p.Approval.ApprovedBy, p.Approval.ApprovedAt
	out.Approval.AuditEventId, out.Approval.LedgerEntry = p.Approval.AuditEventID, p.Approval.LedgerEntry
	return out
}
