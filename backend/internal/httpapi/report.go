package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"

	"timemachine/backend/internal/api/gen"
	"timemachine/backend/internal/auth"
	"timemachine/backend/internal/investigation"
	"timemachine/backend/internal/ledger"
)

// GetReport returns the case report: status dimensions, the evidence ledger, the experimentally
// supported root cause (if any), limitations from the manifest, and the certificate the Judge
// issued (design doc §33.17, roadmap J08). Nothing is filled in that the Judge did not decide:
// without a verdict there is no certificate.
func (s *Server) GetReport(ctx context.Context, req gen.GetReportRequestObject) (gen.GetReportResponseObject, error) {
	p, _ := auth.FromContext(ctx)
	pool := s.Investigations.Pool
	v, err := investigation.Get(ctx, pool, p.ProjectID, req.InvestigationId)
	if errors.Is(err, investigation.ErrNotFound) {
		return gen.GetReport404JSONResponse{NotFoundJSONResponse: notFound(ctx, "investigation")}, nil
	}
	if err != nil {
		return nil, err
	}
	entries, err := ledger.List(ctx, pool, p.ProjectID, req.InvestigationId)
	if err != nil {
		return nil, err
	}
	out := gen.GetReport200JSONResponse{
		InvestigationId:      v.ID,
		Dimensions:           toInvestigation(v).Dimensions,
		ProductionDeployment: ptr(gen.NotPerformed),
		Ledger:               make([]gen.LedgerEntry, 0, len(entries)),
	}
	for _, e := range entries {
		out.Ledger = append(out.Ledger, gen.LedgerEntry{Id: e.Key, Source: e.Source, Expected: optStr(e.Expected),
			Observed: optStr(e.Observed), RunId: optStr(e.RunID), Digest: optStr(e.Digest),
			Result: gen.LedgerEntryResult(e.Result), CreatedAt: e.CreatedAt})
	}

	var root string
	err = pool.QueryRow(ctx, `SELECT description FROM hypotheses WHERE investigation_id = $1 AND status = 'EXPERIMENTALLY_SUPPORTED'
		ORDER BY COALESCE(rank, 1000), hypothesis_key LIMIT 1`, v.ID).Scan(&root)
	if err == nil {
		out.RootCause = &root
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}

	var assumptions []string
	var raw []byte
	err = pool.QueryRow(ctx, `SELECT content->'assumptions' FROM replay_manifests WHERE investigation_id = $1
		ORDER BY manifest_version DESC LIMIT 1`, v.ID).Scan(&raw)
	if err == nil && len(raw) > 0 {
		_ = json.Unmarshal(raw, &assumptions)
	} else if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	if v.ReplayFidelity != nil && *v.ReplayFidelity != "HIGH" {
		assumptions = append(assumptions, fmt.Sprintf("replay fidelity is %s", *v.ReplayFidelity))
	}
	if len(assumptions) > 0 {
		out.Limitations = &assumptions
	}

	// The certificate is the Judge's (Kiro, J04/J05): copied from its latest verdict document.
	var cert map[string]any
	var scope *string
	err = pool.QueryRow(ctx, `SELECT document->'certificate', document->>'scope' FROM verdicts WHERE investigation_id = $1
		ORDER BY attempt_number DESC LIMIT 1`, v.ID).Scan(&cert, &scope)
	switch {
	case err == nil:
		if cert != nil {
			out.Certificate = &cert
		}
		out.ScopeStatement = scope
	case !errors.Is(err, pgx.ErrNoRows):
		return nil, err
	}
	return out, nil
}

// GetCertificatePdf renders the Judge's certificate and the evidence ledger as a PDF (§33.17).
// There is no PDF without a verdict: the certificate is never made up.
func (s *Server) GetCertificatePdf(ctx context.Context, req gen.GetCertificatePdfRequestObject) (gen.GetCertificatePdfResponseObject, error) {
	p, _ := auth.FromContext(ctx)
	pool := s.Investigations.Pool
	entries, err := ledger.List(ctx, pool, p.ProjectID, req.InvestigationId)
	if errors.Is(err, ledger.ErrNotFound) {
		return gen.GetCertificatePdf404JSONResponse{NotFoundJSONResponse: notFound(ctx, "investigation")}, nil
	}
	if err != nil {
		return nil, err
	}
	var cert map[string]any
	err = pool.QueryRow(ctx, `SELECT document->'certificate' FROM verdicts WHERE investigation_id = $1
		ORDER BY attempt_number DESC LIMIT 1`, req.InvestigationId).Scan(&cert)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && cert == nil) {
		return gen.GetCertificatePdf404JSONResponse{NotFoundJSONResponse: gen.NotFoundJSONResponse(errBody(ctx, "NO_CERTIFICATE", "no verdict has been issued for this investigation"))}, nil
	}
	if err != nil {
		return nil, err
	}
	lines := []string{"Investigation " + req.InvestigationId, ""}
	lines = append(lines, flatten("", cert)...)
	lines = append(lines, "", "Evidence ledger")
	for _, e := range entries {
		l := fmt.Sprintf("%s  %-7s %s", e.Key, e.Result, e.Source)
		if e.Observed != "" {
			l += ": " + e.Observed
		}
		lines = append(lines, l)
	}
	body := ledger.PDF("Time Machine - Patch Certificate", lines)
	return gen.GetCertificatePdf200ApplicationpdfResponse{Body: bytes.NewReader(body), ContentLength: int64(len(body))}, nil
}

// flatten prints a JSON object as sorted "key: value" lines, nested keys joined with dots.
func flatten(prefix string, m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []string
	for _, k := range keys {
		name := k
		if prefix != "" {
			name = prefix + "." + k
		}
		if sub, ok := m[k].(map[string]any); ok {
			out = append(out, flatten(name, sub)...)
			continue
		}
		b, _ := json.Marshal(m[k])
		out = append(out, name+": "+strings.Trim(string(b), `"`))
	}
	return out
}
