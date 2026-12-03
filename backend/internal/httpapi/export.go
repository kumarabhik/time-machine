package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"

	"github.com/jackc/pgx/v5"

	"timemachine/backend/internal/api/gen"
	"timemachine/backend/internal/auth"
	"timemachine/backend/internal/export"
	"timemachine/backend/internal/investigation"
	"timemachine/backend/internal/judge"
	"timemachine/backend/internal/manifest"
	"timemachine/backend/internal/project"
	"timemachine/backend/internal/storage"
)

// ExportRegressionTest serves the Go regression-test bundle (L01, design §24.3, §28.7). It is
// built only from what was verified: a MATCHED baseline, the latest attempt whose candidate
// passed the original scenario in every repeat, and the contract rule the Judge held it to, read
// from the contract file only if it still matches the manifest's pin. Anything less is 409.
func (s *Server) ExportRegressionTest(ctx context.Context, req gen.ExportRegressionTestRequestObject) (gen.ExportRegressionTestResponseObject, error) {
	p, _ := auth.FromContext(ctx)
	pool := s.Investigations.Pool
	conflict := func(code, format string, args ...any) gen.ExportRegressionTestResponseObject {
		return gen.ExportRegressionTest409JSONResponse(errBody(ctx, code, fmt.Sprintf(format, args...)))
	}
	v, err := investigation.Get(ctx, pool, p.ProjectID, req.InvestigationId)
	if errors.Is(err, investigation.ErrNotFound) {
		return gen.ExportRegressionTest404JSONResponse{NotFoundJSONResponse: notFound(ctx, "investigation")}, nil
	}
	if err != nil {
		return nil, err
	}
	if v.ReproductionStatus != "MATCHED" {
		return conflict("NOT_REPRODUCED", "the baseline is %s, not MATCHED, so there is nothing valid to export", v.ReproductionStatus), nil
	}

	var service string
	var content []byte
	if err := pool.QueryRow(ctx, `SELECT svc.name, m.content FROM investigations i
		JOIN incidents inc ON inc.id = i.incident_id JOIN services svc ON svc.id = inc.service_id
		JOIN LATERAL (SELECT content FROM replay_manifests WHERE investigation_id = i.id ORDER BY manifest_version DESC LIMIT 1) m ON true
		WHERE i.id = $1`, v.ID).Scan(&service, &content); errors.Is(err, pgx.ErrNoRows) {
		return conflict("NO_MANIFEST", "the investigation has no replay manifest"), nil
	} else if err != nil {
		return nil, fmt.Errorf("export: load manifest: %w", err)
	}
	var m manifest.Manifest
	if err := json.Unmarshal(content, &m); err != nil {
		return nil, fmt.Errorf("export: manifest: %w", err)
	}

	fix, ok, err := validatedAttempt(ctx, pool, v.ID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return conflict("NOT_VALIDATED", "no candidate passed the original failing scenario in every repeat, so no expectation was verified"), nil
	}

	ri := slices.IndexFunc(s.Regs, func(r project.Registration) bool { return r.Service == service })
	if ri < 0 {
		return conflict("NO_REGISTRATION", "service %s has no registration", service), nil
	}
	reg := s.Regs[ri]
	route := slices.IndexFunc(reg.Routes, func(r project.Route) bool { return r.Route == m.Contract.Route })
	if route < 0 {
		return conflict("NO_ROUTE", "the registration of %s has no route %s", service, m.Contract.Route), nil
	}
	raw, err := os.ReadFile(filepath.Join(s.RepoRoot, filepath.FromSlash(reg.Routes[route].Contract)))
	if err != nil || storage.Digest(raw) != m.Contract.ContractHash {
		return conflict("CONTRACT_PIN_MISMATCH", "the contract file does not match the manifest's pin %s, so its rules cannot be exported", m.Contract.ContractHash), nil
	}
	c, err := judge.ParseContract(raw)
	if err != nil {
		return conflict("CONTRACT_INVALID", "the pinned contract does not parse: %v", err), nil
	}
	ruleAt := slices.IndexFunc(c.Rules, func(r judge.Rule) bool { return r.ID == fix.rule })
	if ruleAt < 0 {
		return conflict("RULE_NOT_IN_CONTRACT", "the pinned contract has no rule %s", fix.rule), nil
	}

	var baseline string
	if err := pool.QueryRow(ctx, `SELECT rr.outcome_class FROM replay_results rr JOIN sandbox_runs sr ON sr.id = rr.sandbox_run_id
		JOIN replay_manifests rm ON rm.id = sr.manifest_id
		WHERE rm.investigation_id = $1 AND sr.run_type = 'BASELINE' AND rr.reproduction_status = 'MATCHED'
		ORDER BY sr.created_at DESC LIMIT 1`, v.ID).Scan(&baseline); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("export: baseline: %w", err)
	}
	if baseline != "" {
		baseline = fmt.Sprintf("commit %s answered %s (baseline MATCHED)", m.Source.CommitSHA, baseline)
	}

	mocks := make([]string, 0, len(m.Dependencies))
	for _, d := range m.Dependencies {
		mocks = append(mocks, d.Name)
	}
	sort.Strings(mocks)
	env := map[string]string{}
	if m.Determinism.FrozenTime != "" {
		env["FROZEN_TIME"] = m.Determinism.FrozenTime
		env["RNG_SEED"] = fmt.Sprint(m.Determinism.RNGSeed)
	}
	// format=go is L01 unchanged; pytest, jest and gtest (P2-07, Claude Code CB4) also need the
	// attempt's verdict to be PROVEN and every evidence digest present.
	bundle, err := export.Build(string(req.Params.Format), export.Input{
		InvestigationID: v.ID, Service: service, Route: m.Contract.Route, Steps: m.Scenario.Steps, Rule: c.Rules[ruleAt],
		ContractVersion: m.Contract.ContractVersion, ContractHash: m.Contract.ContractHash,
		FixtureRef: m.Database.FixtureRef, FixtureDigest: m.Database.FixtureDigest, Env: env, Mocks: mocks,
		Baseline: baseline,
		Fix:      fmt.Sprintf("attempt %d, patch %s, verdict %s; the original scenario passed %d of %d repeats", fix.attempt, fix.patchHash, fix.verdict, fix.passed, fix.runs),
	}, export.Evidence{Verdict: fix.verdict, PatchHash: fix.patchHash})
	switch {
	case errors.Is(err, export.ErrNotProven):
		return conflict("NOT_PROVEN", "%v", err), nil
	case errors.Is(err, export.ErrMissingEvidence):
		return conflict("MISSING_EVIDENCE", "%v", err), nil
	case err != nil:
		return conflict("NOT_EXPORTABLE", "%v", err), nil
	}
	out := gen.ExportRegressionTest200JSONResponse{Format: gen.ExportBundleFormat(bundle.Format), Assumptions: &bundle.Assumptions}
	for _, f := range bundle.Files {
		out.Files = append(out.Files, struct {
			Content string `json:"content"`
			Path    string `json:"path"`
		}{Content: f.Content, Path: f.Path})
	}
	return out, nil
}

type validated struct {
	attempt         int
	patchHash, rule string
	verdict         string
	passed, runs    int
}

// validatedAttempt is the latest attempt whose candidate passed the original scenario (R0) in
// every one of its repeats, all judged against one contract rule.
func validatedAttempt(ctx context.Context, pool interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, investigationID string) (validated, bool, error) {
	var a validated
	err := pool.QueryRow(ctx, `SELECT p.attempt_number, COALESCE(p.patch_hash, ''), COALESCE(max(v.verdict), 'none'),
			min(te.contract_rule), count(*) FILTER (WHERE te.state = 'PASS'), count(*)
		FROM test_executions te JOIN sandbox_runs sr ON sr.id = te.run_id JOIN patches p ON p.id = sr.patch_id
		LEFT JOIN verdicts v ON v.patch_id = p.id
		WHERE p.investigation_id = $1 AND te.suite = 'replay' AND te.case_id = 'R0'
		GROUP BY p.attempt_number, p.patch_hash
		HAVING count(*) >= $2 AND count(*) = count(*) FILTER (WHERE te.state = 'PASS')
		   AND count(DISTINCT te.contract_rule) = 1 AND count(te.contract_rule) = count(*)
		ORDER BY p.attempt_number DESC LIMIT 1`, investigationID, judge.RepeatsPerCase).
		Scan(&a.attempt, &a.patchHash, &a.verdict, &a.rule, &a.passed, &a.runs)
	if errors.Is(err, pgx.ErrNoRows) {
		return a, false, nil
	}
	if err != nil {
		return a, false, fmt.Errorf("export: validated attempt: %w", err)
	}
	return a, true, nil
}
