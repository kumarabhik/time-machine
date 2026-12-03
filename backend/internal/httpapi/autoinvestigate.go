package httpapi

import (
	"context"

	"timemachine/backend/internal/api/gen"
)

// GetAutoInvestigation is GET /projects/{projectId}/auto-investigation (FR19, P2-14): the monitor's
// configuration and the organization's automatic starts in the last hour. Read-only.
func (s *Server) GetAutoInvestigation(ctx context.Context, req gen.GetAutoInvestigationRequestObject) (gen.GetAutoInvestigationResponseObject, error) {
	if s.AutoInvestigation == nil {
		return nil, ErrNotImplemented
	}
	if !sameProject(ctx, req.ProjectId) {
		return gen.GetAutoInvestigation404JSONResponse{NotFoundJSONResponse: notFound(ctx, "project")}, nil
	}
	st, err := s.AutoInvestigation.Status(ctx, req.ProjectId)
	if err != nil {
		return nil, err
	}
	return gen.GetAutoInvestigation200JSONResponse{
		ProjectId: req.ProjectId, Enabled: st.Enabled, Mode: gen.AutoInvestigationStatusMode(st.Mode),
		MaxPerHour: st.MaxPerHour, LookbackHours: st.LookbackHours, StartedLastHour: st.StartedLastHour,
	}, nil
}
