package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"timemachine/backend/internal/api/gen"
	"timemachine/backend/internal/explorer"
)

// The explorer's types carry the contract's JSON names; convert marshals one into its generated
// type, whose schema allows no other field, so a mismatch fails instead of passing silently.
func convert[T any](from any) (T, error) {
	var to T
	b, err := json.Marshal(from)
	if err != nil {
		return to, fmt.Errorf("explorer view: %w", err)
	}
	if err := json.Unmarshal(b, &to); err != nil {
		return to, fmt.Errorf("explorer view: %w", err)
	}
	return to, nil
}

// GetDependencyGraph is GET /projects/{projectId}/dependency-graph (FR17, P2-12).
func (s *Server) GetDependencyGraph(ctx context.Context, req gen.GetDependencyGraphRequestObject) (gen.GetDependencyGraphResponseObject, error) {
	if s.Explorer == nil {
		return nil, ErrNotImplemented
	}
	if !sameProject(ctx, req.ProjectId) {
		return gen.GetDependencyGraph404JSONResponse{NotFoundJSONResponse: notFound(ctx, "project")}, nil
	}
	g, err := s.Explorer.Graph(ctx, req.ProjectId)
	if err != nil {
		return nil, err
	}
	out, err := convert[gen.DependencyGraph](g)
	if err != nil {
		return nil, err
	}
	return gen.GetDependencyGraph200JSONResponse(out), nil
}

// ListTraces is GET /projects/{projectId}/traces (P2-16): the project's recent traces.
func (s *Server) ListTraces(ctx context.Context, req gen.ListTracesRequestObject) (gen.ListTracesResponseObject, error) {
	if s.Explorer == nil {
		return nil, ErrNotImplemented
	}
	if !sameProject(ctx, req.ProjectId) {
		return gen.ListTraces404JSONResponse{NotFoundJSONResponse: notFound(ctx, "project")}, nil
	}
	limit := 20
	if req.Params.Limit != nil {
		limit = *req.Params.Limit
	}
	l, err := s.Explorer.Traces(ctx, req.ProjectId, limit)
	if errors.Is(err, explorer.ErrInvalid) {
		// The contract bounds the limit too; this is the handler's own check (DEC-057).
		return gen.ListTraces422JSONResponse{UnprocessableJSONResponse: gen.UnprocessableJSONResponse(errBody(ctx, "VALIDATION_FAILED", err.Error()))}, nil
	}
	if err != nil {
		return nil, err
	}
	out, err := convert[gen.TraceList](l)
	if err != nil {
		return nil, err
	}
	return gen.ListTraces200JSONResponse(out), nil
}

// GetTrace is GET /projects/{projectId}/traces/{traceId} (P2-16): every stored event of a trace.
func (s *Server) GetTrace(ctx context.Context, req gen.GetTraceRequestObject) (gen.GetTraceResponseObject, error) {
	if s.Explorer == nil {
		return nil, ErrNotImplemented
	}
	if !sameProject(ctx, req.ProjectId) {
		return gen.GetTrace404JSONResponse{NotFoundJSONResponse: notFound(ctx, "project")}, nil
	}
	tr, err := s.Explorer.Trace(ctx, req.ProjectId, req.TraceId)
	switch {
	case errors.Is(err, explorer.ErrNotFound):
		return gen.GetTrace404JSONResponse{NotFoundJSONResponse: notFound(ctx, "trace")}, nil
	case errors.Is(err, explorer.ErrInvalid):
		return gen.GetTrace400JSONResponse{BadRequestJSONResponse: gen.BadRequestJSONResponse(errBody(ctx, "INVALID_TRACE_ID", err.Error()))}, nil
	case err != nil:
		return nil, err
	}
	out, err := convert[gen.Trace](tr)
	if err != nil {
		return nil, err
	}
	return gen.GetTrace200JSONResponse(out), nil
}
