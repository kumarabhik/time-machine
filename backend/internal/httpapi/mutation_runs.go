package httpapi

import (
	"context"
	"errors"

	"timemachine/backend/internal/api/gen"
	"timemachine/backend/internal/auth"
	"timemachine/backend/internal/mutation"
)

// ListMutationRuns is GET /investigations/{id}/mutation-runs (A28.4, P2-09).
func (s *Server) ListMutationRuns(ctx context.Context, req gen.ListMutationRunsRequestObject) (gen.ListMutationRunsResponseObject, error) {
	if s.MutationRuns == nil {
		return nil, ErrNotImplemented
	}
	p, _ := auth.FromContext(ctx)
	items, err := s.MutationRuns.List(ctx, p.ProjectID, req.InvestigationId)
	if errors.Is(err, mutation.ErrNotFound) {
		return gen.ListMutationRuns404JSONResponse{NotFoundJSONResponse: notFound(ctx, "investigation")}, nil
	}
	if err != nil {
		return nil, err
	}
	out := gen.ListMutationRuns200JSONResponse{Items: make([]gen.MutationRun, 0, len(items))}
	for _, r := range items {
		out.Items = append(out.Items, toMutationRun(r))
	}
	return out, nil
}

// StartMutationRun is POST /investigations/{id}/mutation-runs: measure the Prosecutor's tests on
// mutants of the PROVEN patch. A guest may ask only on its own session's investigations.
func (s *Server) StartMutationRun(ctx context.Context, req gen.StartMutationRunRequestObject) (gen.StartMutationRunResponseObject, error) {
	if s.MutationRuns == nil {
		return nil, ErrNotImplemented
	}
	if denied, err := s.guestMayAct(ctx, req.InvestigationId); err != nil || denied != nil {
		if err != nil {
			return nil, err
		}
		return gen.StartMutationRun403JSONResponse{ForbiddenJSONResponse: gen.ForbiddenJSONResponse(*denied)}, nil
	}
	p, _ := auth.FromContext(ctx)
	max := 0
	if req.Body != nil && req.Body.MaxMutants != nil {
		max = *req.Body.MaxMutants // the contract bounds it to 1..6; the service checks again
	}
	by := p.UserID
	if by == "" {
		by = p.Kind + ":" + p.TokenID
	}
	r, err := s.MutationRuns.Start(ctx, p.ProjectID, req.InvestigationId, by, max)
	conflict := func(code string) (gen.StartMutationRunResponseObject, error) {
		return gen.StartMutationRun409JSONResponse{ConflictJSONResponse: gen.ConflictJSONResponse(errBody(ctx, code, err.Error()))}, nil
	}
	switch {
	case errors.Is(err, mutation.ErrNotFound):
		return gen.StartMutationRun404JSONResponse{NotFoundJSONResponse: notFound(ctx, "investigation")}, nil
	case errors.Is(err, mutation.ErrNotProven):
		return conflict("NOT_PROVEN")
	case errors.Is(err, mutation.ErrRunning):
		return conflict("MUTATION_RUNNING")
	case errors.Is(err, mutation.ErrLimit):
		return conflict("MUTATION_LIMIT_REACHED")
	case err != nil:
		return nil, err
	}
	return gen.StartMutationRun202JSONResponse(toMutationRun(r)), nil
}

func toMutationRate(r *mutation.Rate) *gen.MutationRate {
	if r == nil {
		return nil
	}
	return &gen.MutationRate{Killed: r.Killed, Evaluated: r.Evaluated, Lower: float32(r.Lower), Upper: float32(r.Upper),
		Confidence: gen.MutationRateConfidence(r.Confidence), Method: gen.MutationRateMethod(r.Method)}
}

func toMutationRun(r mutation.Run) gen.MutationRun {
	out := gen.MutationRun{RunId: r.ID, InvestigationId: r.InvestigationID, PatchId: r.PatchID, VerdictId: r.VerdictID,
		MaxMutants: r.MaxMutants, Status: gen.MutationRunStatus(r.Status), Error: optStr(r.Error), CreatedAt: r.CreatedAt, CompletedAt: r.CompletedAt}
	res := r.Result
	if res == nil {
		return out
	}
	b := gen.MutationRunBaseline(res.Baseline)
	out.Baseline, out.BaselineDetail = &b, optStr(res.BaselineDetail)
	mutants := make([]gen.MutationMutant, 0, len(res.Mutants))
	for _, m := range res.Mutants {
		killedBy := make([]gen.MutationMutantKilledBy, 0, len(m.KilledBy))
		for _, k := range m.KilledBy {
			killedBy = append(killedBy, gen.MutationMutantKilledBy(k))
		}
		failed := m.FailedCases
		if failed == nil {
			failed = []string{}
		}
		mutants = append(mutants, gen.MutationMutant{Id: m.ID, Path: m.Path, Line: m.Line, Operator: gen.MutationMutantOperator(m.Operator),
			Original: m.Original, Replacement: m.Replacement, Outcome: gen.MutationMutantOutcome(m.Outcome), KilledBy: killedBy,
			FailedCases: failed, Detail: optStr(m.Detail)})
	}
	out.Mutants = &mutants
	s := res.Summary
	out.Summary = &gen.MutationSummary{Mutants: s.Mutants, Evaluated: s.Evaluated, Killed: s.Killed, Survived: s.Survived,
		BuildErrors: s.BuildErrors, Inconclusive: s.Inconclusive, NotRun: s.NotRun, KilledWithoutProsecutor: s.KilledWithoutProsecutor,
		KilledByProsecutor: s.KilledByProsecutor, KilledOnlyByProsecutor: s.KilledOnlyByProsecutor,
		Rate: toMutationRate(s.Rate), RateWithoutProsecutor: toMutationRate(s.RateWithoutProsecutor), Statement: s.Statement, Assumptions: s.Assumptions}
	return out
}
