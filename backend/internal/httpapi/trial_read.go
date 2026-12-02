package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/api/gen"
	"timemachine/backend/internal/auth"
	"timemachine/backend/internal/investigation"
	"timemachine/backend/internal/runview"
)

// The read side of the trial (Q04, design §15, §28.7): what the trusted observers stored for
// every sandbox run, the candidate patches, and the trial as the UI shows it. Every value comes
// from a stored row; nothing is computed or filled in. A holdout appears as a case id, a state,
// failure kinds and counts, never with its inputs or row values (R8.5).

// investigationExists answers 404 for an investigation the caller's project does not have.
func (s *Server) investigationExists(ctx context.Context, id string) (bool, error) {
	p, _ := auth.FromContext(ctx)
	_, err := investigation.Get(ctx, s.Investigations.Pool, p.ProjectID, id)
	if errors.Is(err, investigation.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// storedOutcome is what the stages and the trial store in sandbox_runs.outcome (runview plus
// stage keys); only the runview part is served.
type storedOutcome struct {
	runview.Evidence
	DurationMS *int64 `json:"duration_ms"`
}

// storedHost is the host monitor's report as stored (sandbox.HostReport field names).
type storedHost struct {
	OOMKilled       *bool `json:"OOMKilled"`
	ExitCode        *int  `json:"ExitCode"`
	MemoryPeakBytes *int  `json:"MemoryPeakBytes"`
	PIDsPeak        *int  `json:"PIDsPeak"`
	LogBytes        *int  `json:"LogBytes"`
}

// GetResults lists every sandbox run of the investigation, oldest first, with its executions.
func (s *Server) GetResults(ctx context.Context, req gen.GetResultsRequestObject) (gen.GetResultsResponseObject, error) {
	ok, err := s.investigationExists(ctx, req.InvestigationId)
	if err != nil {
		return nil, err
	}
	if !ok {
		return gen.GetResults404JSONResponse{NotFoundJSONResponse: notFound(ctx, "investigation")}, nil
	}
	pool := s.Investigations.Pool
	rows, err := pool.Query(ctx, `SELECT r.id, r.run_type, r.status, r.patch_id, COALESCE(r.commit_sha, ''), COALESCE(r.actual_image_digest, ''),
		r.outcome, r.resource_usage, m.content->'database'->>'fixture_digest', rr.outcome_class, rr.reproduction_status
		FROM sandbox_runs r JOIN replay_manifests m ON m.id = r.manifest_id
		LEFT JOIN LATERAL (SELECT outcome_class, reproduction_status FROM replay_results WHERE sandbox_run_id = r.id ORDER BY created_at DESC LIMIT 1) rr ON true
		WHERE m.investigation_id = $1 AND r.run_type <> 'BRANCH' ORDER BY r.created_at, r.id`, req.InvestigationId)
	if err != nil {
		return nil, fmt.Errorf("results: %w", err)
	}
	defer rows.Close()
	out := gen.GetResults200JSONResponse{Runs: []gen.SandboxRun{}}
	index := map[string]int{}
	for rows.Next() {
		var id, runType, status, commit, image string
		var patchID, fixture, class, repro *string
		var outcomeRaw, usageRaw []byte
		if err := rows.Scan(&id, &runType, &status, &patchID, &commit, &image, &outcomeRaw, &usageRaw, &fixture, &class, &repro); err != nil {
			return nil, fmt.Errorf("results: %w", err)
		}
		run, err := sandboxRun(id, runType, status, patchID, commit, image, fixture, class, repro, outcomeRaw, usageRaw)
		if err != nil {
			return nil, err
		}
		index[id] = len(out.Runs)
		out.Runs = append(out.Runs, run)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("results: %w", err)
	}
	if err := attachExecutions(ctx, pool, req.InvestigationId, out.Runs, index); err != nil {
		return nil, err
	}
	return out, nil
}

func sandboxRun(id, runType, status string, patchID *string, commit, image string, fixture, class, repro *string, outcomeRaw, usageRaw []byte) (gen.SandboxRun, error) {
	run := gen.SandboxRun{Id: id, RunType: gen.SandboxRunRunType(runType), Status: gen.SandboxRunStatus(status), PatchId: patchID, FixtureDigest: fixture}
	if commit != "" {
		run.CommitSha = &commit
	}
	if image != "" {
		run.ActualImageDigest = &image
	}
	if len(outcomeRaw) > 0 {
		var o storedOutcome
		if err := json.Unmarshal(outcomeRaw, &o); err != nil {
			return run, fmt.Errorf("results: run %s outcome: %w", id, err)
		}
		if o.DurationMS != nil {
			d := int(*o.DurationMS)
			run.DurationMs = &d
		}
		steps := make([]gen.RunStep, 0, len(o.Steps))
		for _, st := range o.Steps {
			step := gen.RunStep{Status: st.Status, Transport: st.Transport}
			if st.ID != "" {
				stepID := st.ID
				step.Id = &stepID
			}
			steps = append(steps, step)
		}
		run.Steps = &steps
		if o.DBChanges != nil {
			changes, err := rowChanges(*o.DBChanges)
			if err != nil {
				return run, fmt.Errorf("results: run %s row changes: %w", id, err)
			}
			run.DbChanges = &changes
		}
		if o.MockCalls != nil {
			run.MockCalls = &gen.MockCalls{Counts: o.MockCalls.Counts, Ok: o.MockCalls.OK}
		}
		if n := len(o.Steps); n > 0 && o.Steps[n-1].Status > 0 {
			hs := o.Steps[n-1].Status
			if run.Outcome == nil {
				run.Outcome = &gen.ReplayOutcome{}
			}
			run.Outcome.HttpStatus = &hs
		}
	}
	if class != nil || repro != nil {
		if run.Outcome == nil {
			run.Outcome = &gen.ReplayOutcome{}
		}
		run.Outcome.OutcomeClass = class
		if repro != nil {
			rs := gen.ReplayOutcomeReproductionStatus(*repro)
			run.Outcome.ReproductionStatus = &rs
		}
	}
	if len(usageRaw) > 0 {
		var h storedHost
		if err := json.Unmarshal(usageRaw, &h); err != nil {
			return run, fmt.Errorf("results: run %s host report: %w", id, err)
		}
		run.ResourceUsage = &gen.ResourceUsage{}
		run.ResourceUsage.Host = &struct {
			CpuSeconds      *float32 `json:"cpu_seconds,omitempty"`
			ExitCode        *int     `json:"exit_code,omitempty"`
			LogBytes        *int     `json:"log_bytes,omitempty"`
			MemoryPeakBytes *int     `json:"memory_peak_bytes,omitempty"`
			OomKilled       *bool    `json:"oom_killed,omitempty"`
			PidsPeak        *int     `json:"pids_peak,omitempty"`
		}{ExitCode: h.ExitCode, LogBytes: h.LogBytes, MemoryPeakBytes: h.MemoryPeakBytes, OomKilled: h.OOMKilled, PidsPeak: h.PIDsPeak}
	}
	return run, nil
}

// rowChanges converts the stored runview changes into the generated type through JSON, so the
// generated nested struct is never spelled out by hand.
func rowChanges(in []runview.RowChange) ([]gen.RowChange, error) {
	b, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	out := []gen.RowChange{}
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// attachExecutions adds each run's test executions. Failures are served as their kinds only.
func attachExecutions(ctx context.Context, pool *pgxpool.Pool, investigationID string, runs []gen.SandboxRun, index map[string]int) error {
	rows, err := pool.Query(ctx, `SELECT x.run_id, x.suite, x.case_id, x.repeat_no, x.outcome_class, x.state, x.failures, x.observations_ref
		FROM test_executions x JOIN sandbox_runs r ON r.id = x.run_id JOIN replay_manifests m ON m.id = r.manifest_id
		WHERE m.investigation_id = $1 ORDER BY x.run_id, x.suite, x.case_id, x.repeat_no`, investigationID)
	if err != nil {
		return fmt.Errorf("results: executions: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var runID, suite, caseID, class, state string
		var repeat int
		var failuresRaw []byte
		var ref *string
		if err := rows.Scan(&runID, &suite, &caseID, &repeat, &class, &state, &failuresRaw, &ref); err != nil {
			return fmt.Errorf("results: executions: %w", err)
		}
		var failures []struct {
			Kind string `json:"kind"`
		}
		if err := json.Unmarshal(failuresRaw, &failures); err != nil {
			return fmt.Errorf("results: execution %s/%s/%d failures: %w", suite, caseID, repeat, err)
		}
		kinds := make([]string, 0, len(failures))
		for _, f := range failures {
			kinds = append(kinds, f.Kind)
		}
		su := gen.CaseExecutionSuite(suite)
		ex := gen.CaseExecution{Suite: &su, CaseId: caseID, RepeatNo: repeat, OutcomeClass: class, State: gen.CheckState(state), Failures: &kinds, ObservationsRef: ref}
		i, ok := index[runID]
		if !ok {
			continue
		}
		if runs[i].Executions == nil {
			runs[i].Executions = &[]gen.CaseExecution{}
		}
		*runs[i].Executions = append(*runs[i].Executions, ex)
	}
	return rows.Err()
}

// ListPatches lists the candidate patches, one per Defense attempt.
func (s *Server) ListPatches(ctx context.Context, req gen.ListPatchesRequestObject) (gen.ListPatchesResponseObject, error) {
	ok, err := s.investigationExists(ctx, req.InvestigationId)
	if err != nil {
		return nil, err
	}
	if !ok {
		return gen.ListPatches404JSONResponse{NotFoundJSONResponse: notFound(ctx, "investigation")}, nil
	}
	rows, err := s.Investigations.Pool.Query(ctx, `SELECT id, attempt_number, status, base_commit, COALESCE(tree_hash, ''), edits,
		policy_violations, literal_warnings, provenance FROM patches WHERE investigation_id = $1 ORDER BY attempt_number`, req.InvestigationId)
	if err != nil {
		return nil, fmt.Errorf("patches: %w", err)
	}
	defer rows.Close()
	out := gen.ListPatches200JSONResponse{Items: []gen.Patch{}}
	for rows.Next() {
		var p gen.Patch
		var status, base, tree, prov string
		var edits, violations, warnings []byte
		if err := rows.Scan(&p.Id, &p.AttemptNumber, &status, &base, &tree, &edits, &violations, &warnings, &prov); err != nil {
			return nil, fmt.Errorf("patches: %w", err)
		}
		p.Status, p.BaseCommit = gen.PatchStatus(status), &base
		if tree != "" {
			p.TreeHash = &tree
		}
		if prov == string(gen.LIVE) || prov == string(gen.REPLAY) || prov == string(gen.RECORDED) {
			pv := gen.Provenance(prov)
			p.Provenance = &pv
		}
		var v, w []string
		for _, f := range []struct {
			raw  []byte
			into any
			name string
		}{{edits, &p.Edits, "edits"}, {violations, &v, "policy_violations"}, {warnings, &w, "literal_warnings"}} {
			if err := json.Unmarshal(f.raw, f.into); err != nil {
				return nil, fmt.Errorf("patches: %s %s: %w", p.Id, f.name, err)
			}
		}
		p.PolicyViolations, p.LiteralWarnings = &v, &w
		out.Items = append(out.Items, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("patches: %w", err)
	}
	return out, nil
}

// GetTrial is the trial as the UI shows it: hypotheses, attempts with the Judge's stored
// document, the visible Prosecutor cases with their status and reason (never their requests),
// the holdout counts of the latest verdict and the latest candidate verdict (R8.5).
func (s *Server) GetTrial(ctx context.Context, req gen.GetTrialRequestObject) (gen.GetTrialResponseObject, error) {
	ok, err := s.investigationExists(ctx, req.InvestigationId)
	if err != nil {
		return nil, err
	}
	if !ok {
		return gen.GetTrial404JSONResponse{NotFoundJSONResponse: notFound(ctx, "investigation")}, nil
	}
	pool := s.Investigations.Pool
	id := req.InvestigationId
	doc := map[string]any{"investigation_id": id, "attempts": []any{}, "prosecutor_cases": []any{}, "hypotheses": []any{}}

	hyps, err := queryMaps(ctx, pool, `SELECT hypothesis_key, description, observation, evidence_refs, contradicting_evidence, experiment, status, rank
		FROM hypotheses WHERE investigation_id = $1 ORDER BY rank NULLS LAST, hypothesis_key`, id, func(r pgx.Rows) (map[string]any, error) {
		var key, desc, obs, status string
		var ev, contra, exp []byte
		var rank *int
		if err := r.Scan(&key, &desc, &obs, &ev, &contra, &exp, &status, &rank); err != nil {
			return nil, err
		}
		h := map[string]any{"id": key, "hypothesis": desc, "observation": obs, "evidence": json.RawMessage(ev),
			"contradicting_evidence": json.RawMessage(contra), "experiment": json.RawMessage(exp), "status": status}
		if rank != nil {
			h["rank"] = *rank
		}
		return h, nil
	})
	if err != nil {
		return nil, err
	}
	doc["hypotheses"] = hyps

	attempts, err := queryMaps(ctx, pool, `SELECT p.attempt_number, p.id, v.document FROM patches p
		LEFT JOIN verdicts v ON v.investigation_id = p.investigation_id AND v.attempt_number = p.attempt_number
		WHERE p.investigation_id = $1 ORDER BY p.attempt_number`, id, func(r pgx.Rows) (map[string]any, error) {
		var n int
		var patchID string
		var verdict []byte
		if err := r.Scan(&n, &patchID, &verdict); err != nil {
			return nil, err
		}
		a := map[string]any{"attempt_number": n, "patch_id": patchID}
		if len(verdict) > 0 {
			a["verdict"] = json.RawMessage(verdict)
		}
		return a, nil
	})
	if err != nil {
		return nil, err
	}
	doc["attempts"] = attempts

	cases, err := queryMaps(ctx, pool, `SELECT case_id, COALESCE(case_json->>'intent', ''), status, reject_reason, contract_rule
		FROM prosecutor_tests WHERE investigation_id = $1 AND visibility = 'visible' ORDER BY case_id`, id, func(r pgx.Rows) (map[string]any, error) {
		var caseID, intent, status string
		var reason, rule *string
		if err := r.Scan(&caseID, &intent, &status, &reason, &rule); err != nil {
			return nil, err
		}
		c := map[string]any{"case_id": caseID, "status": status}
		if intent != "" {
			c["intent"] = intent
		}
		if reason != nil {
			c["reject_reason"] = *reason
		}
		if rule != nil {
			c["contract_rule"] = *rule
		}
		return c, nil
	})
	if err != nil {
		return nil, err
	}
	doc["prosecutor_cases"] = cases

	var holdouts []byte
	err = pool.QueryRow(ctx, `SELECT document->'counts'->'holdouts' FROM verdicts WHERE investigation_id = $1
		ORDER BY attempt_number DESC LIMIT 1`, id).Scan(&holdouts)
	switch {
	case err == nil && len(holdouts) > 0 && string(holdouts) != "null":
		doc["holdouts"] = json.RawMessage(holdouts)
	case err != nil && !errors.Is(err, pgx.ErrNoRows):
		return nil, fmt.Errorf("trial: holdout counts: %w", err)
	}
	var final *string
	if err := pool.QueryRow(ctx, `SELECT candidate_verdict FROM investigations WHERE id = $1`, id).Scan(&final); err != nil {
		return nil, fmt.Errorf("trial: verdict: %w", err)
	}
	if final != nil && *final != "" {
		doc["final_verdict"] = *final
	}

	b, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("trial: %w", err)
	}
	var out gen.Trial
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("trial: %w", err)
	}
	return gen.GetTrial200JSONResponse(out), nil
}

// queryMaps runs a query with one argument and maps every row.
func queryMaps(ctx context.Context, pool *pgxpool.Pool, sql, arg string, row func(pgx.Rows) (map[string]any, error)) ([]map[string]any, error) {
	rows, err := pool.Query(ctx, sql, arg)
	if err != nil {
		return nil, fmt.Errorf("trial: %w", err)
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		m, err := row(rows)
		if err != nil {
			return nil, fmt.Errorf("trial: %w", err)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
