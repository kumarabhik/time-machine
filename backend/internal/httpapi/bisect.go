package httpapi

import (
	"context"
	"errors"
	"fmt"

	"timemachine/backend/internal/api/gen"
	"timemachine/backend/internal/auth"
	"timemachine/backend/internal/bisect"
)

// StartBisect is POST /investigations/{id}/bisect (P2-03, §24.1): queue a Git bisect of a finished
// investigation whose baseline MATCHED. Guests may bisect only their own session's investigations.
func (s *Server) StartBisect(ctx context.Context, req gen.StartBisectRequestObject) (gen.StartBisectResponseObject, error) {
	if s.Bisects == nil {
		return nil, ErrNotImplemented
	}
	if denied, err := s.guestMayAct(ctx, req.InvestigationId); err != nil || denied != nil {
		if err != nil {
			return nil, err
		}
		return gen.StartBisect403JSONResponse{ForbiddenJSONResponse: gen.ForbiddenJSONResponse(*denied)}, nil
	}
	p, _ := auth.FromContext(ctx)
	r := bisect.StartRequest{ProjectID: p.ProjectID, InvestigationID: req.InvestigationId, RequestedBy: p.UserID}
	if r.RequestedBy == "" {
		r.RequestedBy = p.Kind + ":" + p.TokenID
	}
	unprocessable := func(code, msg string) (gen.StartBisectResponseObject, error) {
		return gen.StartBisect422JSONResponse{UnprocessableJSONResponse: gen.UnprocessableJSONResponse(errBody(ctx, code, msg))}, nil
	}
	if req.Body != nil {
		if req.Body.GoodCommit != nil {
			r.GoodCommit = *req.Body.GoodCommit
		}
		if req.Body.Repeats != nil {
			// The contract bounds it too; 0 would otherwise mean the default here.
			if n := *req.Body.Repeats; n < 1 || n > bisect.MaxRepeats {
				return unprocessable("VALIDATION_FAILED", fmt.Sprintf("repeats must be 1 to %d", bisect.MaxRepeats))
			}
			r.Repeats = *req.Body.Repeats
		}
	}

	v, err := s.Bisects.Start(ctx, r)
	conflict := func(code string) (gen.StartBisectResponseObject, error) {
		return gen.StartBisect409JSONResponse{ConflictJSONResponse: gen.ConflictJSONResponse(errBody(ctx, code, err.Error()))}, nil
	}
	switch {
	case errors.Is(err, bisect.ErrNotFound):
		return gen.StartBisect404JSONResponse{NotFoundJSONResponse: notFound(ctx, "investigation")}, nil
	case errors.Is(err, bisect.ErrActive):
		return conflict("INVESTIGATION_ACTIVE")
	case errors.Is(err, bisect.ErrNotMatched):
		return conflict("BASELINE_NOT_MATCHED")
	case errors.Is(err, bisect.ErrExists):
		return conflict("BISECT_EXISTS")
	case errors.Is(err, bisect.ErrGoodRequired):
		return unprocessable("GOOD_COMMIT_REQUIRED", err.Error())
	case errors.Is(err, bisect.ErrNotOnHistory):
		return unprocessable("GOOD_COMMIT_NOT_ON_HISTORY", err.Error())
	case errors.Is(err, bisect.ErrGoodIncompatible):
		return unprocessable("GOOD_COMMIT_INCOMPATIBLE", err.Error())
	case errors.Is(err, bisect.ErrBadCommit), errors.Is(err, bisect.ErrInvalid):
		return unprocessable("VALIDATION_FAILED", err.Error())
	case err != nil:
		return nil, err
	}
	return gen.StartBisect202JSONResponse(toBisect(v)), nil
}

// GetBisect is GET /investigations/{id}/bisect: the newest bisect of the investigation.
func (s *Server) GetBisect(ctx context.Context, req gen.GetBisectRequestObject) (gen.GetBisectResponseObject, error) {
	if s.Bisects == nil {
		return nil, ErrNotImplemented
	}
	p, _ := auth.FromContext(ctx)
	v, err := s.Bisects.Get(ctx, p.ProjectID, req.InvestigationId)
	if errors.Is(err, bisect.ErrNotFound) {
		return gen.GetBisect404JSONResponse{NotFoundJSONResponse: notFound(ctx, "bisect")}, nil
	}
	if err != nil {
		return nil, err
	}
	return gen.GetBisect200JSONResponse(toBisect(v)), nil
}

func toBisect(v bisect.View) gen.Bisect {
	out := gen.Bisect{
		BisectId: v.ID, InvestigationId: v.InvestigationID, Status: gen.BisectStatus(v.Status),
		GoodCommit: v.GoodCommit, BadCommit: v.BadCommit, RangeSize: v.RangeSize, Repeats: v.Repeats,
		LastGoodCommit: optional(v.LastGood), FirstBadCommit: optional(v.FirstBad), Candidates: v.Candidates,
		Reason: optional(v.Reason), Assumptions: v.Assumptions, EvidenceHash: optional(v.EvidenceHash),
		CreatedAt: v.CreatedAt, CompletedAt: v.CompletedAt, Steps: []gen.BisectStep{},
	}
	if out.Candidates == nil {
		out.Candidates = []string{}
	}
	for _, st := range v.Steps {
		created := st.CreatedAt
		g := gen.BisectStep{Step: st.Number, CommitSha: st.Commit, Position: st.Position, Outcome: gen.BisectStepOutcome(st.Outcome),
			Reason: st.Reason, EvidenceHash: optional(st.EvidenceHash), CreatedAt: &created}
		g.Runs = make([]struct {
			OutcomeClass       string                               `json:"outcome_class"`
			ReproductionStatus gen.BisectStepRunsReproductionStatus `json:"reproduction_status"`
			SignatureHash      string                               `json:"signature_hash"`
		}, len(st.Runs))
		for i, r := range st.Runs {
			g.Runs[i].OutcomeClass, g.Runs[i].SignatureHash = r.OutcomeClass, r.SignatureHash
			g.Runs[i].ReproductionStatus = gen.BisectStepRunsReproductionStatus(r.ReproductionStatus)
		}
		out.Steps = append(out.Steps, g)
	}
	return out
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
