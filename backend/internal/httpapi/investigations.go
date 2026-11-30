package httpapi

import (
	"context"
	"errors"

	"timemachine/backend/internal/api/gen"
	"timemachine/backend/internal/auth"
	"timemachine/backend/internal/investigation"
)

// StartInvestigation queues an investigation; one active per incident (design doc §15.1, §33.10,
// roadmap T04).
func (s *Server) StartInvestigation(ctx context.Context, req gen.StartInvestigationRequestObject) (gen.StartInvestigationResponseObject, error) {
	p, _ := auth.FromContext(ctx)
	if s.Demo != nil {
		if refused := startRefusal(ctx, s.Demo.CheckStart(isGuest(ctx))); refused != nil {
			return refused, nil
		}
	}
	r := investigation.StartRequest{
		ProjectID:      p.ProjectID,
		IncidentID:     req.IncidentId,
		RequestedBy:    p.UserID,
		IdempotencyKey: req.Params.IdempotencyKey,
		Mode:           string(req.Body.Mode),
	}
	if isGuest(ctx) {
		r.SessionID = demoSession(ctx)
		r.Admit = s.Demo.Admit(r.SessionID)
	}
	if req.Body.MaxPatchAttempts != nil {
		r.MaxPatchAttempts = *req.Body.MaxPatchAttempts
	}
	if req.Body.AllowApproximateReplay != nil {
		r.AllowApproximate = *req.Body.AllowApproximateReplay
	}
	if req.Body.OccurrenceId != nil {
		r.OccurrenceID = *req.Body.OccurrenceId
	}

	started, err := s.Investigations.Start(ctx, r)
	if refused := startRefusal(ctx, err); refused != nil {
		return refused, nil
	}
	var active *investigation.ActiveExistsError
	switch {
	case errors.Is(err, investigation.ErrIncidentNotFound):
		return gen.StartInvestigation404JSONResponse{NotFoundJSONResponse: notFound(ctx, "incident")}, nil
	case errors.Is(err, investigation.ErrOccurrenceNotFound):
		return gen.StartInvestigation404JSONResponse{NotFoundJSONResponse: gen.NotFoundJSONResponse(errBody(ctx, "OCCURRENCE_NOT_FOUND", err.Error()))}, nil
	case errors.As(err, &active):
		return gen.StartInvestigation409JSONResponse{
			Code: "ACTIVE_INVESTIGATION_EXISTS", Message: "an investigation is already active for this incident",
			RequestId: RequestID(ctx), ExistingInvestigationId: &active.ExistingID,
		}, nil
	case errors.Is(err, investigation.ErrIdempotencyMismatch):
		return gen.StartInvestigation409JSONResponse{
			Code: "IDEMPOTENCY_KEY_REUSED", Message: "this Idempotency-Key was used with a different request",
			RequestId: RequestID(ctx),
		}, nil
	case err != nil:
		return nil, err
	}
	base := BasePath + "/investigations/" + started.InvestigationID
	return gen.StartInvestigation202JSONResponse{
		InvestigationId: started.InvestigationID,
		IncidentId:      started.IncidentID,
		Status:          gen.InvestigationState(started.Status),
		StatusUrl:       base,
		EventsUrl:       base + "/events",
	}, nil
}

// toInvestigation converts the stored view. Fidelity not yet assessed is shown as FORENSIC, the
// lowest claim, because the contract requires a value (§33.2 fail closed).
func toInvestigation(v investigation.View) gen.Investigation {
	fid := gen.Fidelity("FORENSIC")
	if v.ReplayFidelity != nil {
		fid = gen.Fidelity(*v.ReplayFidelity)
	}
	mode, llm := gen.InvestigationMode(v.Mode), gen.InvestigationLlmMode(v.LLMMode)
	return gen.Investigation{
		Id: v.ID, IncidentId: v.IncidentID, State: gen.InvestigationState(v.Status), Version: v.Version,
		Mode: &mode, LlmMode: &llm, PinnedOccurrenceId: optStr(v.PinnedOccurrenceID), PolicyVersion: optStr(v.PolicyVersion),
		CreatedAt: v.CreatedAt, StartedAt: v.StartedAt, CompletedAt: v.CompletedAt, FailureReason: v.FailureReason,
		Dimensions: gen.StatusDimensions{
			InvestigationStatus:  gen.StatusDimensionsInvestigationStatus(investigation.InvestigationStatus(investigation.State(v.Status))),
			ReproductionStatus:   gen.StatusDimensionsReproductionStatus(v.ReproductionStatus),
			ReplayFidelity:       fid,
			CandidateVerdict:     gen.Verdict(v.CandidateVerdict),
			CausalConfidence:     gen.StatusDimensionsCausalConfidence(v.CausalConfidence),
			InfrastructureStatus: gen.StatusDimensionsInfrastructureStatus(v.InfrastructureStatus),
			HumanDecision:        gen.StatusDimensionsHumanDecision(v.HumanDecision),
		},
	}
}

// GetInvestigation returns one investigation's state and status dimensions.
func (s *Server) GetInvestigation(ctx context.Context, req gen.GetInvestigationRequestObject) (gen.GetInvestigationResponseObject, error) {
	p, _ := auth.FromContext(ctx)
	v, err := investigation.Get(ctx, s.Investigations.Pool, p.ProjectID, req.InvestigationId)
	if errors.Is(err, investigation.ErrNotFound) {
		return gen.GetInvestigation404JSONResponse{NotFoundJSONResponse: notFound(ctx, "investigation")}, nil
	}
	if err != nil {
		return nil, err
	}
	return gen.GetInvestigation200JSONResponse(toInvestigation(v)), nil
}

// SubmitContext answers WAITING_FOR_CONTEXT with missing inputs or an explicit approval of an
// approximate replay (design doc §14.2, §33.11, roadmap M06).
func (s *Server) SubmitContext(ctx context.Context, req gen.SubmitContextRequestObject) (gen.SubmitContextResponseObject, error) {
	p, _ := auth.FromContext(ctx)
	if denied, err := s.guestMayAct(ctx, req.InvestigationId); err != nil || denied != nil {
		if err != nil {
			return nil, err
		}
		return gen.SubmitContext403JSONResponse{ForbiddenJSONResponse: gen.ForbiddenJSONResponse(*denied)}, nil
	}
	sub := investigation.ContextSubmission{ProjectID: p.ProjectID, InvestigationID: req.InvestigationId, SubmittedBy: p.UserID}
	if req.Body.Inputs != nil {
		for _, in := range *req.Body.Inputs {
			sub.Inputs = append(sub.Inputs, investigation.ContextInput{Name: in.Name, Value: in.Value})
		}
	}
	if req.Body.ProceedApproximate != nil {
		sub.ProceedApproximate = *req.Body.ProceedApproximate
	}
	err := s.Investigations.SubmitContext(ctx, sub)
	conflict := func(code string) gen.SubmitContext409JSONResponse {
		return gen.SubmitContext409JSONResponse{ConflictJSONResponse: gen.ConflictJSONResponse(errBody(ctx, code, err.Error()))}
	}
	switch {
	case errors.Is(err, investigation.ErrNotFound):
		return gen.SubmitContext404JSONResponse{NotFoundJSONResponse: notFound(ctx, "investigation")}, nil
	case errors.Is(err, investigation.ErrNotWaiting), errors.Is(err, investigation.ErrConflict):
		return conflict("NOT_WAITING_FOR_CONTEXT"), nil
	case errors.Is(err, investigation.ErrNoManifest):
		return conflict("NO_MANIFEST"), nil
	case errors.Is(err, investigation.ErrInputNotAccepted), errors.Is(err, investigation.ErrDuplicateInputName):
		return conflict("CONTEXT_INPUT_NOT_ACCEPTED"), nil
	case errors.Is(err, investigation.ErrEmptySubmission):
		return conflict("EMPTY_CONTEXT"), nil
	case err != nil:
		return nil, err
	}
	v, err := investigation.Get(ctx, s.Investigations.Pool, p.ProjectID, req.InvestigationId)
	if err != nil {
		return nil, err
	}
	return gen.SubmitContext202JSONResponse(toInvestigation(v)), nil
}

// CancelInvestigation requests cancellation; idempotent, and it races completion through the
// versioned state update (design doc §33.9, roadmap Q03). The response state shows who won.
func (s *Server) CancelInvestigation(ctx context.Context, req gen.CancelInvestigationRequestObject) (gen.CancelInvestigationResponseObject, error) {
	p, _ := auth.FromContext(ctx)
	if denied, err := s.guestMayAct(ctx, req.InvestigationId); err != nil || denied != nil {
		if err != nil {
			return nil, err
		}
		return gen.CancelInvestigation403JSONResponse{ForbiddenJSONResponse: gen.ForbiddenJSONResponse(*denied)}, nil
	}
	v, err := investigation.Cancel(ctx, s.Investigations.Pool, p.ProjectID, req.InvestigationId)
	if errors.Is(err, investigation.ErrNotFound) {
		return gen.CancelInvestigation404JSONResponse{NotFoundJSONResponse: notFound(ctx, "investigation")}, nil
	}
	if err != nil {
		return nil, err
	}
	return gen.CancelInvestigation202JSONResponse(toInvestigation(v)), nil
}
