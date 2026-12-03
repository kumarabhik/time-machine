package httpapi

import (
	"context"
	"errors"

	"timemachine/backend/internal/api/gen"
	"timemachine/backend/internal/auth"
	"timemachine/backend/internal/reprotrial"
)

// ListReproductionTrials is GET /investigations/{id}/reproduction-trials (FR32, P2-08).
func (s *Server) ListReproductionTrials(ctx context.Context, req gen.ListReproductionTrialsRequestObject) (gen.ListReproductionTrialsResponseObject, error) {
	if s.ReproductionTrials == nil {
		return nil, ErrNotImplemented
	}
	p, _ := auth.FromContext(ctx)
	items, err := s.ReproductionTrials.List(ctx, p.ProjectID, req.InvestigationId)
	if errors.Is(err, reprotrial.ErrNotFound) {
		return gen.ListReproductionTrials404JSONResponse{NotFoundJSONResponse: notFound(ctx, "investigation")}, nil
	}
	if err != nil {
		return nil, err
	}
	out := gen.ListReproductionTrials200JSONResponse{Items: make([]gen.ReproductionTrial, 0, len(items))}
	for _, t := range items {
		out.Items = append(out.Items, toTrial(t))
	}
	return out, nil
}

// StartReproductionTrial is POST /investigations/{id}/reproduction-trials: replay the pinned
// baseline n times and report how often the failure occurs. A guest may ask only on its own
// session's investigations.
func (s *Server) StartReproductionTrial(ctx context.Context, req gen.StartReproductionTrialRequestObject) (gen.StartReproductionTrialResponseObject, error) {
	if s.ReproductionTrials == nil {
		return nil, ErrNotImplemented
	}
	if denied, err := s.guestMayAct(ctx, req.InvestigationId); err != nil || denied != nil {
		if err != nil {
			return nil, err
		}
		return gen.StartReproductionTrial403JSONResponse{ForbiddenJSONResponse: gen.ForbiddenJSONResponse(*denied)}, nil
	}
	p, _ := auth.FromContext(ctx)
	runs := 0
	if req.Body != nil && req.Body.Runs != nil {
		runs = *req.Body.Runs // the contract bounds it to 2..10; the service checks again
	}
	by := p.UserID
	if by == "" {
		by = p.Kind + ":" + p.TokenID
	}
	t, err := s.ReproductionTrials.Start(ctx, p.ProjectID, req.InvestigationId, by, runs)
	conflict := func(code string) (gen.StartReproductionTrialResponseObject, error) {
		return gen.StartReproductionTrial409JSONResponse{ConflictJSONResponse: gen.ConflictJSONResponse(errBody(ctx, code, err.Error()))}, nil
	}
	switch {
	case errors.Is(err, reprotrial.ErrNotFound):
		return gen.StartReproductionTrial404JSONResponse{NotFoundJSONResponse: notFound(ctx, "investigation")}, nil
	case errors.Is(err, reprotrial.ErrNotReady):
		return conflict("TRIAL_NOT_READY")
	case errors.Is(err, reprotrial.ErrRunning):
		return conflict("TRIAL_RUNNING")
	case errors.Is(err, reprotrial.ErrLimit):
		return conflict("TRIAL_LIMIT_REACHED")
	case err != nil:
		return nil, err
	}
	return gen.StartReproductionTrial202JSONResponse(toTrial(t)), nil
}

func toTrial(t reprotrial.Trial) gen.ReproductionTrial {
	out := gen.ReproductionTrial{
		TrialId: t.ID, InvestigationId: t.InvestigationID, Status: gen.ReproductionTrialStatus(t.Status),
		RunsRequested: t.RunsRequested, Runs: make([]gen.ReproductionTrialRun, 0, len(t.Runs)), CreatedAt: t.CreatedAt, CompletedAt: t.CompletedAt,
	}
	for _, r := range t.Runs {
		run := gen.ReproductionTrialRun{RunNo: r.No, Status: gen.ReproductionTrialRunStatus(r.Status),
			Reason: optStr(r.Reason), OutcomeClass: optStr(r.OutcomeClass), SignatureHash: optStr(r.SignatureHash)}
		if r.Status != reprotrial.Queued && r.Status != reprotrial.Errored {
			run.DurationMs = ptr(int(r.DurationMS))
		}
		out.Runs = append(out.Runs, run)
	}
	if sm := t.Summary; sm != nil && t.Status == reprotrial.StatusCompleted {
		c := gen.ReproductionTrialClassification(sm.Classification)
		out.Classification, out.InfrastructureErrors, out.Statement = &c, ptr(sm.Errors), optStr(sm.Statement)
		if r := sm.Rate; r != nil {
			out.Rate = &gen.ReproductionRate{Reproduced: r.Reproduced, Observed: r.Observed, Lower: float32(r.Lower), Upper: float32(r.Upper),
				Confidence: gen.ReproductionRateConfidence(r.Confidence), Method: gen.ReproductionRateMethod(r.Method)}
		}
	}
	return out
}
