package httpapi

import (
	"context"
	"errors"

	"timemachine/backend/internal/api/gen"
	"timemachine/backend/internal/auth"
	"timemachine/backend/internal/ledger"
)

// VerifyLedger is GET /investigations/{id}/ledger/verification (P2-28, A33.17). It recomputes the
// hash chain on every call and answers 200 with BROKEN, never an error, when it does not verify.
func (s *Server) VerifyLedger(ctx context.Context, req gen.VerifyLedgerRequestObject) (gen.VerifyLedgerResponseObject, error) {
	p, _ := auth.FromContext(ctx)
	v, err := ledger.Verify(ctx, s.Investigations.Pool, s.Anchors, p.ProjectID, req.InvestigationId)
	if errors.Is(err, ledger.ErrNotFound) {
		return gen.VerifyLedger404JSONResponse{NotFoundJSONResponse: notFound(ctx, "investigation")}, nil
	}
	if err != nil {
		return nil, err
	}
	out := gen.VerifyLedger200JSONResponse{InvestigationId: v.InvestigationID, Status: gen.LedgerVerificationStatus(v.Status),
		Entries: v.Entries, Chained: v.Chained, Legacy: v.Legacy, Assumptions: v.Assumptions}
	if v.HeadKey != "" {
		out.HeadKey = &v.HeadKey
	}
	if v.HeadHash != "" {
		out.HeadHash = &v.HeadHash
	}
	if v.Failure != nil {
		out.Failure = &struct {
			EntryKey string `json:"entry_key"`
			Reason   string `json:"reason"`
		}{EntryKey: v.Failure.EntryKey, Reason: v.Failure.Reason}
	}
	out.Anchor.Status = gen.LedgerVerificationAnchorStatus(v.Anchor.Status)
	if v.Anchor.HeadKey != "" {
		out.Anchor.HeadKey = &v.Anchor.HeadKey
	}
	if v.Anchor.HeadHash != "" {
		out.Anchor.HeadHash = &v.Anchor.HeadHash
	}
	if !v.Anchor.AnchoredAt.IsZero() {
		out.Anchor.AnchoredAt = &v.Anchor.AnchoredAt
	}
	if v.Anchor.Detail != "" {
		out.Anchor.Detail = &v.Anchor.Detail
	}
	return out, nil
}

// AnchorLedger is POST /investigations/{id}/ledger/anchor (P2-28). The router allows it only with
// configure (admin). A chain that does not verify is never anchored.
func (s *Server) AnchorLedger(ctx context.Context, req gen.AnchorLedgerRequestObject) (gen.AnchorLedgerResponseObject, error) {
	if s.Anchors == nil {
		return nil, ErrNotImplemented
	}
	p, _ := auth.FromContext(ctx)
	a, err := ledger.AnchorHead(ctx, s.Investigations.Pool, s.Anchors, p.ProjectID, req.InvestigationId)
	conflict := func(code string) (gen.AnchorLedgerResponseObject, error) {
		return gen.AnchorLedger409JSONResponse{ConflictJSONResponse: gen.ConflictJSONResponse(errBody(ctx, code, err.Error()))}, nil
	}
	switch {
	case errors.Is(err, ledger.ErrNotFound):
		return gen.AnchorLedger404JSONResponse{NotFoundJSONResponse: notFound(ctx, "investigation")}, nil
	case errors.Is(err, ledger.ErrBroken):
		return conflict("LEDGER_BROKEN")
	case errors.Is(err, ledger.ErrNothingToAnchor):
		return conflict("NOTHING_TO_ANCHOR")
	case err != nil:
		return nil, err
	}
	return gen.AnchorLedger201JSONResponse{InvestigationId: a.InvestigationID, HeadKey: a.HeadKey, HeadHash: a.HeadHash,
		Entries: a.Entries, AnchoredAt: a.AnchoredAt, Location: a.Location}, nil
}
