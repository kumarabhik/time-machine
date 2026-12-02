package httpapi

import (
	"context"
	"errors"
	"time"

	"timemachine/backend/internal/api/gen"
	"timemachine/backend/internal/auth"
	"timemachine/backend/internal/jury"
)

// RecordJuryAction is POST /investigations/{id}/jury (P2-05, §28.1): a human's comment, acceptance
// or rejection, with a reason. It never changes the Judge's verdict; the router allows it only with
// review_patch (developer or admin), so viewers and guests are refused before this runs.
func (s *Server) RecordJuryAction(ctx context.Context, req gen.RecordJuryActionRequestObject) (gen.RecordJuryActionResponseObject, error) {
	if s.Jury == nil {
		return nil, ErrNotImplemented
	}
	p, _ := auth.FromContext(ctx)
	r := jury.Request{ProjectID: p.ProjectID, InvestigationID: req.InvestigationId, ActorID: p.UserID}
	if req.Body != nil {
		r.Action, r.Reason = string(req.Body.Action), req.Body.Reason
		if req.Body.Check != nil {
			r.Check = *req.Body.Check
		}
	}
	a, err := s.Jury.Record(ctx, r)
	unprocessable := func(code string) (gen.RecordJuryActionResponseObject, error) {
		return gen.RecordJuryAction422JSONResponse{UnprocessableJSONResponse: gen.UnprocessableJSONResponse(errBody(ctx, code, err.Error()))}, nil
	}
	conflict := func(code string) (gen.RecordJuryActionResponseObject, error) {
		return gen.RecordJuryAction409JSONResponse{ConflictJSONResponse: gen.ConflictJSONResponse(errBody(ctx, code, err.Error()))}, nil
	}
	switch {
	case errors.Is(err, jury.ErrNotFound):
		return gen.RecordJuryAction404JSONResponse{NotFoundJSONResponse: notFound(ctx, "investigation")}, nil
	case errors.Is(err, jury.ErrInvalid):
		return unprocessable("VALIDATION_FAILED")
	case errors.Is(err, jury.ErrUnknownCheck):
		return unprocessable("UNKNOWN_CHECK")
	case errors.Is(err, jury.ErrActive):
		return conflict("INVESTIGATION_ACTIVE")
	case errors.Is(err, jury.ErrNoVerdict):
		return conflict("NO_VERDICT")
	case err != nil:
		return nil, err
	}
	return gen.RecordJuryAction201JSONResponse(toJuryAction(a)), nil
}

// GetJury is GET /investigations/{id}/jury: the Judge's latest verdict as stored, beside the human
// decision and every jury action.
func (s *Server) GetJury(ctx context.Context, req gen.GetJuryRequestObject) (gen.GetJuryResponseObject, error) {
	if s.Jury == nil {
		return nil, ErrNotImplemented
	}
	p, _ := auth.FromContext(ctx)
	rec, err := s.Jury.Get(ctx, p.ProjectID, req.InvestigationId)
	if errors.Is(err, jury.ErrNotFound) {
		return gen.GetJury404JSONResponse{NotFoundJSONResponse: notFound(ctx, "investigation")}, nil
	}
	if err != nil {
		return nil, err
	}
	out := gen.GetJury200JSONResponse{InvestigationId: rec.InvestigationID, HumanDecision: gen.JuryRecordHumanDecision(rec.HumanDecision),
		Actions: make([]gen.JuryAction, 0, len(rec.Actions))}
	if rec.Judge != nil {
		out.Judge = &struct {
			AttemptNumber int                        `json:"attempt_number"`
			IssuedAt      time.Time                  `json:"issued_at"`
			Verdict       gen.JuryRecordJudgeVerdict `json:"verdict"`
			VerdictId     string                     `json:"verdict_id"`
		}{AttemptNumber: rec.Judge.AttemptNumber, IssuedAt: rec.Judge.IssuedAt, Verdict: gen.JuryRecordJudgeVerdict(rec.Judge.Verdict), VerdictId: rec.Judge.VerdictID}
	}
	for _, a := range rec.Actions {
		out.Actions = append(out.Actions, toJuryAction(a))
	}
	return out, nil
}

func toJuryAction(a jury.Action) gen.JuryAction {
	return gen.JuryAction{
		JuryActionId: a.ID, InvestigationId: a.InvestigationID, VerdictId: a.VerdictID, JudgeVerdict: gen.JuryActionJudgeVerdict(a.JudgeVerdict),
		Action: gen.JuryActionAction(a.Action), Reason: a.Reason, Check: optional(a.Check), OverridesJudge: a.OverridesJudge,
		ActorId: a.ActorID, LedgerEntry: a.LedgerEntry, AuditEventId: a.AuditEventID, OccurredAt: a.OccurredAt,
	}
}
