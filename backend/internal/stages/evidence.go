package stages

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"timemachine/backend/internal/agentkey"
	"timemachine/backend/internal/manifest"
	"timemachine/backend/internal/project"
	"timemachine/backend/internal/repository"
)

// maxEvidenceBytes bounds each evidence item, so one large diff can't crowd out the rest.
const maxEvidenceBytes = 16 << 10

// DetectiveInput is what the Detective is asked about (§12.1, §33.14 "Detective can see").
type DetectiveInput struct {
	Summary  string
	Evidence []agentkey.Labeled
}

// DetectiveEvidence assembles the Detective's evidence for one investigation (roadmap M2):
//   - the failing request and error from the manifest;
//   - the baseline replay observation;
//   - the commit diff;
//   - the source file at the failing location.
//
// Everything is redacted data that the agent treats as untrusted. Install-specific values
// (investigation, job and run IDs, clone names) are normalized, so the evidence set hash, and
// with it the replay key, is the same on every install (review F-7, R07).
func (d *Deps) DetectiveEvidence(ctx context.Context, investigationID string, reg project.Registration, m manifest.Manifest) (DetectiveInput, error) {
	volatile := map[string]string{investigationID: "<investigation>"}
	rows, err := d.Pool.Query(ctx, `SELECT id FROM jobs WHERE investigation_id = $1`, investigationID)
	if err != nil {
		return DetectiveInput{}, err
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return DetectiveInput{}, err
		}
		volatile[id] = "<job>"
	}
	rows.Close()

	var items []agentkey.Evidence
	add := func(kind, content string) {
		content = agentkey.Normalize(content, volatile)
		if len(content) > maxEvidenceBytes {
			content = content[:maxEvidenceBytes] + "\n[truncated]"
		}
		if strings.TrimSpace(content) != "" {
			items = append(items, agentkey.Evidence{Kind: kind, Content: content})
		}
	}

	sig := m.ExpectedFailure.StrictSignature
	for _, step := range m.Scenario.Steps {
		b, _ := json.Marshal(step.Request)
		add("request", "step "+step.StepID+": "+string(b))
	}
	add("error", fmt.Sprintf("%s at %s:%d (%s)\nin-app frames, innermost first:\n  %s",
		sig.ErrorType, sig.Location.File, sig.Location.Line, sig.OutcomeClass, strings.Join(sig.AppFrames, "\n  ")))

	var outcome []byte
	var repro string
	err = d.Pool.QueryRow(ctx, `SELECT sr.outcome, rr.reproduction_status FROM sandbox_runs sr
		JOIN replay_results rr ON rr.sandbox_run_id = sr.id
		JOIN replay_manifests rm ON rm.id = sr.manifest_id
		WHERE rm.investigation_id = $1 AND sr.run_type = 'BASELINE' ORDER BY sr.created_at DESC LIMIT 1`, investigationID).Scan(&outcome, &repro)
	if err == nil {
		var o map[string]any
		if json.Unmarshal(outcome, &o) == nil {
			delete(o, "timings") // wall times differ on every run and machine
			delete(o, "warm_clone")
			delete(o, "image")
			b, _ := json.Marshal(o)
			add("replay_observation", "baseline replay of "+m.Source.CommitSHA+" ("+repro+"): "+string(b))
		}
	}

	repo := filepath.Join(d.RepoRoot, filepath.FromSlash(reg.Repository.LocalPath))
	if diff, err := repository.Diff(ctx, repo, m.Source.CommitSHA); err == nil {
		msg, _ := repository.Message(ctx, repo, m.Source.CommitSHA)
		add("commit_diff", "commit "+m.Source.CommitSHA+"\nmessage:\n"+msg+"\ndiff:\n"+diff)
	}
	if sig.Location.File != "" {
		if src, err := repository.ReadFile(ctx, repo, m.Source.CommitSHA, sig.Location.File); err == nil {
			add("source_file", sig.Location.File+" at "+m.Source.CommitSHA+":\n"+string(src))
		}
	}

	labeled, err := agentkey.Label(items)
	if err != nil {
		return DetectiveInput{}, err
	}
	summary := fmt.Sprintf("%s fails with %s (%s) at %s:%d on commit %s. Replay fidelity: %s.",
		sig.Operation, sig.ErrorType, sig.OutcomeClass, sig.Location.File, sig.Location.Line, m.Source.CommitSHA, m.Fidelity)
	return DetectiveInput{Summary: summary, Evidence: labeled}, nil
}
