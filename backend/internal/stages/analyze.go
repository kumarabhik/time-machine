package stages

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"timemachine/backend/internal/agentclient"
	"timemachine/backend/internal/agentkey"
	"timemachine/backend/internal/investigation"
	"timemachine/backend/internal/manifest"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/storage"
	"timemachine/backend/internal/worker"
)

// AgentConfig is how stages call the agent service.
type AgentConfig struct {
	Client         *agentclient.Client
	LLMMode        string // live | replay
	Model          agentkey.Model
	PromptVersions map[string]string // role -> prompt version
	PolicyVersion  string
	Deadline       time.Duration
}

// EventAgentMessage is an agent's answer shown in the courtroom, with its provenance.
const EventAgentMessage = "agent_message"

// Analyze runs the ANALYZING stage (§12.1, §28.2, roadmap M3): the Detective proposes ranked
// hypotheses from labelled evidence. Agents may only SUSPECT or SUPPORT. EXPERIMENTALLY_SUPPORTED
// is set only after an experiment runs (J06), and the Judge, never an agent, issues verdicts.
//
// When a trial stage is installed (Kiro's J05, docs/WORK_SPLIT.md), the investigation moves on to
// GENERATING_PATCH. Until then it stays in ANALYZING with the hypotheses recorded.
func (d *Deps) Analyze(ctx context.Context, l *queue.Lease) (worker.Result, error) {
	st, err := d.load(ctx, l.InvestigationID)
	if err != nil {
		return worker.Result{}, err
	}
	if st.Status != investigation.Analyzing {
		return worker.Result{}, worker.Permanent(fmt.Errorf("analyze job found investigation in %s", st.Status))
	}
	if d.Agents == nil || d.Agents.Client == nil {
		return worker.Result{}, worker.Permanent(errors.New("no agent service configured"))
	}
	reg, err := d.registration(st.Service)
	if err != nil {
		return worker.Result{}, worker.Permanent(err)
	}
	var content []byte
	if err := d.Pool.QueryRow(ctx, `SELECT content FROM replay_manifests WHERE investigation_id = $1
		ORDER BY manifest_version DESC LIMIT 1`, l.InvestigationID).Scan(&content); err != nil {
		return worker.Result{}, fmt.Errorf("load manifest: %w", err)
	}
	var m manifest.Manifest
	if err := json.Unmarshal(content, &m); err != nil {
		return worker.Result{}, worker.Permanent(err)
	}
	in, err := d.DetectiveEvidence(ctx, l.InvestigationID, reg, m)
	if err != nil {
		return worker.Result{}, err
	}

	resp, err := d.Agents.Client.Do(ctx, agentclient.Call{
		Role: "detective", InvestigationID: l.InvestigationID, PromptVersion: d.Agents.PromptVersions["detective"],
		PolicyVersion: d.Agents.PolicyVersion, Model: d.Agents.Model, LLMMode: d.Agents.LLMMode, Deadline: d.Agents.Deadline,
		Evidence: in.Evidence, Fields: map[string]any{"incident_summary": in.Summary},
	})
	var se *agentclient.ServiceError
	switch {
	case agentclient.IsUnavailableRecording(err):
		// Replay mode has no answer for this exact evidence: never a near match (§33.14).
		return worker.Result{}, worker.Permanent(err)
	case errors.Is(err, agentclient.ErrInvalidResponse), errors.Is(err, agentclient.ErrWrongAnswer):
		return worker.Result{}, worker.Permanent(err)
	case errors.As(err, &se) && se.Code == "SCHEMA_INVALID_AFTER_RETRY", errors.As(err, &se) && se.Code == "UNKNOWN_EVIDENCE_ID":
		return worker.Result{}, worker.Permanent(err)
	case err != nil:
		return worker.Result{}, err // timeouts, rate limits: retried
	}
	var out struct {
		Hypotheses []struct {
			ID                    string          `json:"id"`
			Hypothesis            string          `json:"hypothesis"`
			Observation           string          `json:"observation"`
			Evidence              []string        `json:"evidence"`
			ContradictingEvidence []string        `json:"contradicting_evidence"`
			Experiment            json.RawMessage `json:"experiment"`
			Status                string          `json:"status"`
			Rank                  *int            `json:"rank"`
		} `json:"hypotheses"`
	}
	if err := json.Unmarshal(resp.Body, &out); err != nil {
		return worker.Result{}, worker.Permanent(err)
	}
	known := map[string]bool{}
	for _, e := range in.Evidence {
		known[e.ID] = true
	}
	for _, h := range out.Hypotheses {
		for _, id := range append(append([]string{}, h.Evidence...), h.ContradictingEvidence...) {
			if !known[id] {
				return worker.Result{}, worker.Permanent(fmt.Errorf("hypothesis %s cites evidence %s that was not provided", h.ID, id))
			}
		}
	}

	return worker.Result{Write: func(ctx context.Context, tx pgx.Tx) error {
		for _, h := range out.Hypotheses {
			ev, _ := json.Marshal(h.Evidence)
			contra, _ := json.Marshal(h.ContradictingEvidence)
			if _, err := tx.Exec(ctx, `INSERT INTO hypotheses (id, investigation_id, hypothesis_key, description, observation,
				evidence_refs, contradicting_evidence, experiment, status, rank, provenance)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
				ON CONFLICT (investigation_id, hypothesis_key) DO NOTHING`,
				storage.NewID("hyp"), l.InvestigationID, h.ID, h.Hypothesis, h.Observation, ev, contra, h.Experiment, h.Status, h.Rank,
				resp.Provenance); err != nil {
				return fmt.Errorf("store hypothesis %s: %w", h.ID, err)
			}
		}
		var recording any
		if len(resp.Recording) > 0 {
			_ = json.Unmarshal(resp.Recording, &recording)
		}
		if _, err := investigation.AppendEvent(ctx, tx, l.InvestigationID, EventAgentMessage, map[string]any{
			"role": "detective", "replay_key": resp.ReplayKey, "hypotheses": len(out.Hypotheses),
			"evidence_items": len(in.Evidence), "recording": recording,
		}, resp.Provenance); err != nil {
			return err
		}
		if d.TrialInstalled {
			if _, err := investigation.Move(ctx, tx, l.InvestigationID, investigation.Analyzing, investigation.GeneratingPatch, st.Version, ""); err != nil {
				return err
			}
			_, err := queue.Enqueue(ctx, tx, queue.NewJob{InvestigationID: l.InvestigationID, Type: JobTrial,
				IdempotencyKey: JobTrial + ":" + l.InvestigationID})
			return err
		}
		_, err := investigation.AppendEvent(ctx, tx, l.InvestigationID, investigation.EventStatus, map[string]any{
			"to": investigation.Analyzing, "note": "hypotheses recorded; the trial stage is not installed yet",
		}, "")
		return err
	}}, nil
}
