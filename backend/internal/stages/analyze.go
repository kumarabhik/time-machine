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
	"timemachine/backend/internal/budget"
	"timemachine/backend/internal/investigation"
	"timemachine/backend/internal/ledger"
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
	// ProviderRequests is the investigation's agent budget in provider requests (§35.5); 0 means
	// the default of 12. The Detective call reserves from the same budget as the trial's calls.
	ProviderRequests int
}

func (a *AgentConfig) providerCap() int {
	if a.ProviderRequests > 0 {
		return a.ProviderRequests
	}
	return 12
}

// EventAgentMessage is an agent's answer shown in the courtroom, with its provenance.
const EventAgentMessage = "agent_message"

// Analyze runs the ANALYZING stage (§12.1, §28.2, roadmap M3): the Detective proposes ranked
// hypotheses from labelled evidence. Agents may only SUSPECT or SUPPORT. EXPERIMENTALLY_SUPPORTED
// is set only after an experiment runs (J06), and the Judge, never an agent, issues verdicts.
//
// It then queues the causal experiments (J06); the experiment stage hands over to the trial.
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

	b := &budget.Budget{Pool: d.Pool}
	resp, err := b.AgentCall(ctx, l, l.InvestigationID, "detective:0", d.Agents.providerCap(), d.Agents.Client, agentclient.Call{
		Role: "detective", InvestigationID: l.InvestigationID, PromptVersion: d.Agents.PromptVersions["detective"],
		PolicyVersion: d.Agents.PolicyVersion, Model: d.Agents.Model, LLMMode: d.Agents.LLMMode, Deadline: d.Agents.Deadline,
		Evidence: in.Evidence, Fields: map[string]any{"incident_summary": in.Summary},
	})
	var se *agentclient.ServiceError
	switch {
	case errors.Is(err, budget.ErrBudget):
		// nothing was left, or the service spent the whole allowance: the investigation stops
		// UNRESOLVED (budget), with no verdict (§35.5 rules 2 and 3, ERR-057)
		msg := err.Error()
		return worker.Result{Write: func(ctx context.Context, tx pgx.Tx) error {
			if _, err := investigation.AppendEvent(ctx, tx, l.InvestigationID, investigation.EventError, map[string]any{
				"kind": "budget", "resource": string(budget.ProviderRequests), "message": msg,
			}, ""); err != nil {
				return err
			}
			_, err := investigation.Move(ctx, tx, l.InvestigationID, investigation.Analyzing, investigation.Unresolved, st.Version, "budget: provider_requests")
			return err
		}}, nil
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
		if err := recordCausalConfidence(ctx, tx, l.InvestigationID); err != nil {
			return err
		}
		var hyps []ledger.Entry
		for _, h := range out.Hypotheses {
			hyps = append(hyps, ledger.Entry{Source: "detective_hypothesis " + h.ID + " (" + resp.Provenance + ")", Observed: h.Hypothesis,
				Expected: h.Observation, Digest: resp.ReplayKey, Result: ledger.Info})
		}
		if _, err := ledger.Append(ctx, tx, l.InvestigationID, hyps...); err != nil {
			return err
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
		// Causal experiments next (J06); the experiment stage hands over to the trial.
		_, err := queue.Enqueue(ctx, tx, queue.NewJob{InvestigationID: l.InvestigationID, Type: JobExperiment,
			IdempotencyKey: JobExperiment + ":" + l.InvestigationID})
		return err
	}}, nil
}
