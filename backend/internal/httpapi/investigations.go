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
	r := investigation.StartRequest{
		ProjectID:      p.ProjectID,
		IncidentID:     req.IncidentId,
		RequestedBy:    p.UserID,
		IdempotencyKey: req.Params.IdempotencyKey,
		Mode:           string(req.Body.Mode),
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
