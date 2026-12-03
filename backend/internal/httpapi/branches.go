package httpapi

import (
	"context"
	"encoding/json"
	"errors"

	"timemachine/backend/internal/api/gen"
	"timemachine/backend/internal/auth"
	"timemachine/backend/internal/branch"
)

// ListBranches is GET /investigations/{id}/branches (design A24.2, P2-01).
func (s *Server) ListBranches(ctx context.Context, req gen.ListBranchesRequestObject) (gen.ListBranchesResponseObject, error) {
	if s.Branches == nil {
		return nil, ErrNotImplemented
	}
	p, _ := auth.FromContext(ctx)
	items, err := s.Branches.List(ctx, p.ProjectID, req.InvestigationId)
	if errors.Is(err, branch.ErrNotFound) {
		return gen.ListBranches404JSONResponse{NotFoundJSONResponse: notFound(ctx, "investigation")}, nil
	}
	if err != nil {
		return nil, err
	}
	out := gen.ListBranches200JSONResponse{Items: make([]gen.Branch, 0, len(items))}
	for _, b := range items {
		g, err := toBranch(b)
		if err != nil {
			return nil, err
		}
		out.Items = append(out.Items, g)
	}
	return out, nil
}

// CreateBranch is POST /investigations/{id}/branches: one replay with one factor changed. The same
// delta again answers the existing branch.
func (s *Server) CreateBranch(ctx context.Context, req gen.CreateBranchRequestObject) (gen.CreateBranchResponseObject, error) {
	if s.Branches == nil {
		return nil, ErrNotImplemented
	}
	if denied, err := s.guestMayAct(ctx, req.InvestigationId); err != nil || denied != nil {
		if err != nil {
			return nil, err
		}
		return gen.CreateBranch403JSONResponse{ForbiddenJSONResponse: gen.ForbiddenJSONResponse(*denied)}, nil
	}
	if req.Body == nil {
		return gen.CreateBranch400JSONResponse{BadRequestJSONResponse: gen.BadRequestJSONResponse(errBody(ctx, "INVALID_BRANCH", "a request body is required"))}, nil
	}
	in := branch.Request{Kind: branch.Kind(req.Body.Kind), Label: req.Body.Label}
	if req.Body.CommitSha != nil {
		in.CommitSHA = *req.Body.CommitSha
	}
	if req.Body.RequestOverride != nil {
		raw, err := json.Marshal(req.Body.RequestOverride)
		if err != nil {
			return nil, err
		}
		in.RequestOverride = raw
	}
	p, _ := auth.FromContext(ctx)
	b, _, err := s.Branches.Create(ctx, p.ProjectID, req.InvestigationId, in)
	switch {
	case errors.Is(err, branch.ErrNotFound):
		return gen.CreateBranch404JSONResponse{NotFoundJSONResponse: notFound(ctx, "investigation")}, nil
	case errors.Is(err, branch.ErrInvalid):
		return gen.CreateBranch400JSONResponse{BadRequestJSONResponse: gen.BadRequestJSONResponse(errBody(ctx, "INVALID_BRANCH", err.Error()))}, nil
	case errors.Is(err, branch.ErrLimit):
		return gen.CreateBranch409JSONResponse{ConflictJSONResponse: gen.ConflictJSONResponse(errBody(ctx, "BRANCH_LIMIT_REACHED", err.Error()))}, nil
	case errors.Is(err, branch.ErrNotReady):
		return gen.CreateBranch409JSONResponse{ConflictJSONResponse: gen.ConflictJSONResponse(errBody(ctx, "BRANCH_NOT_READY", err.Error()))}, nil
	case err != nil:
		return nil, err
	}
	g, err := toBranch(b)
	if err != nil {
		return nil, err
	}
	return gen.CreateBranch202JSONResponse(g), nil
}

func toBranch(b branch.Branch) (gen.Branch, error) {
	var delta map[string]any
	if err := json.Unmarshal(b.Delta, &delta); err != nil {
		return gen.Branch{}, err
	}
	out := gen.Branch{
		BranchId: b.ID, InvestigationId: b.InvestigationID, Parent: gen.Baseline, Kind: gen.BranchKind(b.Kind), Label: b.Label,
		Delta: delta, DeltaHash: b.DeltaHash, Status: gen.BranchStatus(b.Status), CreatedAt: b.CreatedAt, CompletedAt: b.CompletedAt,
	}
	if len(b.Assumptions) > 0 {
		a := b.Assumptions
		out.Assumptions = &a
	}
	if b.Fidelity != "" {
		f := gen.BranchFidelity(b.Fidelity)
		out.Fidelity = &f
	}
	if r := b.Result; r != nil {
		g := gen.BranchResult{Comparison: gen.BranchResultComparison(r.Comparison), Reason: r.Reason}
		g.OutcomeClass, g.RunId, g.SignatureHash, g.CommitSha = optStr(r.OutcomeClass), optStr(r.RunID), optStr(r.SignatureHash), optStr(r.CommitSHA)
		if r.HTTPStatus != 0 {
			g.HttpStatus = ptr(r.HTTPStatus)
		}
		out.Result = &g
	}
	return out, nil
}
