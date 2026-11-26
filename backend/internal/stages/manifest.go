package stages

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"timemachine/backend/internal/collector"
	"timemachine/backend/internal/investigation"
	"timemachine/backend/internal/ledger"
	"timemachine/backend/internal/manifest"
	"timemachine/backend/internal/project"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/storage"
	"timemachine/backend/internal/worker"
)

// invState is the part of the investigation a stage reads before working.
type invState struct {
	Status           investigation.State
	Version          int
	AllowApproximate bool
	Mode             string
	Service          string
}

func (d *Deps) load(ctx context.Context, id string) (invState, error) {
	var s invState
	var status string
	err := d.Pool.QueryRow(ctx, `SELECT i.status, i.version, i.allow_approximate, i.mode, svc.name
		FROM investigations i JOIN incidents inc ON inc.id = i.incident_id JOIN services svc ON svc.id = inc.service_id
		WHERE i.id = $1`, id).Scan(&status, &s.Version, &s.AllowApproximate, &s.Mode, &s.Service)
	s.Status = investigation.State(status)
	return s, err
}

func (d *Deps) registration(service string) (project.Registration, error) {
	for _, r := range d.Regs {
		if r.Service == service {
			return r, nil
		}
	}
	return project.Registration{}, fmt.Errorf("no service registration for %q", service)
}

// Manifest runs the evidence and manifest stage (§14.1, §33.11, roadmap W2):
//   - "investigate" jobs start from QUEUED and pass COLLECTING_EVIDENCE and BUILDING_MANIFEST;
//   - "build_manifest" jobs start from BUILDING_MANIFEST after context arrived, and build the
//     next manifest version on top of the latest one.
//
// The sealed manifest is stored and the next state chosen in the completion transaction:
// FORENSIC, or APPROXIMATE without an explicit approval, waits for context; otherwise the
// baseline replay is queued. Evidence that can't form a manifest ends INCONCLUSIVE.
func (d *Deps) Manifest(ctx context.Context, l *queue.Lease) (worker.Result, error) {
	st, err := d.load(ctx, l.InvestigationID)
	if err != nil {
		return worker.Result{}, err
	}
	var path []investigation.State // transitions to make, in order
	switch {
	case l.Type == JobInvestigate && st.Status == investigation.Queued:
		path = []investigation.State{investigation.CollectingEvidence, investigation.BuildingManifest}
	case l.Type == JobBuildManifest && st.Status == investigation.BuildingManifest:
	default:
		// Cancelled or already moved on: nothing to do, and nothing to write.
		return worker.Result{}, worker.Permanent(fmt.Errorf("%s job found investigation in %s", l.Type, st.Status))
	}
	reg, err := d.registration(st.Service)
	if err != nil {
		return worker.Result{}, worker.Permanent(err)
	}

	sealed, buildErr := d.buildManifest(ctx, l.InvestigationID, reg)
	var dataErr bool
	for _, e := range []error{collector.ErrUnknownDeployment, collector.ErrNoContract, collector.ErrNoRequest} {
		dataErr = dataErr || errors.Is(buildErr, e)
	}
	if buildErr != nil && !dataErr {
		return worker.Result{}, buildErr
	}

	return worker.Result{Write: func(ctx context.Context, tx pgx.Tx) error {
		from, v := st.Status, st.Version
		move := func(to investigation.State, reason string) error {
			nv, err := investigation.Move(ctx, tx, l.InvestigationID, from, to, v, reason)
			from, v = to, nv
			return err
		}
		for _, to := range path {
			if err := move(to, ""); err != nil {
				return err
			}
		}
		if dataErr {
			if _, err := investigation.AppendEvent(ctx, tx, l.InvestigationID, investigation.EventError,
				map[string]any{"stage": "manifest", "message": buildErr.Error()}, ""); err != nil {
				return err
			}
			return move(investigation.Inconclusive, buildErr.Error())
		}
		if _, err := collector.Store(ctx, tx, sealed); err != nil {
			return err
		}
		mm := sealed.Manifest
		scenario, _ := json.Marshal(mm.Scenario)
		if _, err := ledger.Append(ctx, tx, l.InvestigationID,
			ledger.Entry{Source: fmt.Sprintf("replay_manifest v%d", mm.ManifestVersion), Observed: sealed.Feasibility.Fidelity, Digest: sealed.ContentHash, Result: ledger.Info},
			ledger.Entry{Source: "historical_commit", Observed: mm.Source.CommitSHA, Result: ledger.Info},
			ledger.Entry{Source: "original_request", Observed: mm.Scenario.ScenarioID, Digest: storage.Digest(scenario), Result: ledger.Info},
			ledger.Entry{Source: "db_fixture", Observed: mm.Database.FixtureRef, Digest: mm.Database.FixtureDigest, Result: ledger.Info},
			ledger.Entry{Source: "business_contract " + mm.Contract.Route, Observed: fmt.Sprintf("v%d", mm.Contract.ContractVersion), Digest: mm.Contract.ContractHash, Result: ledger.Info},
		); err != nil {
			return err
		}
		f := sealed.Feasibility
		if _, err := tx.Exec(ctx, `UPDATE investigations SET replay_fidelity = $2 WHERE id = $1`, l.InvestigationID, f.Fidelity); err != nil {
			return err
		}
		if _, err := investigation.AppendEvent(ctx, tx, l.InvestigationID, investigation.EventFeasibility, map[string]any{
			"manifest_version": sealed.Manifest.ManifestVersion, "manifest_hash": sealed.ContentHash, "feasibility": f,
		}, ""); err != nil {
			return err
		}
		if !f.CanReplay || (f.RequiresConfirmation && !st.AllowApproximate) {
			return move(investigation.WaitingForContext, f.Message)
		}
		if err := move(investigation.Reproducing, ""); err != nil {
			return err
		}
		_, err := queue.Enqueue(ctx, tx, queue.NewJob{
			InvestigationID: l.InvestigationID, Type: JobReproduce,
			IdempotencyKey: fmt.Sprintf("%s:%s:m%d", JobReproduce, l.InvestigationID, sealed.Manifest.ManifestVersion),
			Payload:        map[string]any{"manifest_version": sealed.Manifest.ManifestVersion},
		})
		return err
	}}, nil
}

// buildManifest builds version 1, or the next version with the latest human context applied.
func (d *Deps) buildManifest(ctx context.Context, investigationID string, reg project.Registration) (manifest.Sealed, error) {
	ev, err := collector.LoadEvidence(ctx, d.Pool, investigationID)
	if err != nil {
		return manifest.Sealed{}, err
	}
	m, inputs, err := collector.Build(ctx, ev, reg, d.Collector)
	if err != nil {
		return manifest.Sealed{}, err
	}
	var prevVersion int
	var prevHash string
	err = d.Pool.QueryRow(ctx, `SELECT manifest_version, content_hash FROM replay_manifests
		WHERE investigation_id = $1 ORDER BY manifest_version DESC LIMIT 1`, investigationID).Scan(&prevVersion, &prevHash)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return manifest.Sealed{}, err
	default:
		m.ManifestVersion, m.ParentManifestHash = prevVersion+1, prevHash
		if err := d.applyContext(ctx, investigationID, inputs, &m); err != nil {
			return manifest.Sealed{}, err
		}
	}
	v, err := manifest.NewValidator(d.RepoRoot)
	if err != nil {
		return manifest.Sealed{}, err
	}
	return manifest.Seal(m, inputs, v)
}

// applyContext marks every input a person supplied as INFERRED from human context: never
// CAPTURED, so typed values can't lift fidelity to HIGH (DEC-026).
func (d *Deps) applyContext(ctx context.Context, investigationID string, inputs map[string]manifest.InputRecord, m *manifest.Manifest) error {
	var raw []byte
	var seq int
	err := d.Pool.QueryRow(ctx, `SELECT sequence, inputs FROM investigation_context
		WHERE investigation_id = $1 ORDER BY sequence DESC LIMIT 1`, investigationID).Scan(&seq, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var supplied map[string]json.RawMessage
	if err := json.Unmarshal(raw, &supplied); err != nil {
		return fmt.Errorf("context inputs: %w", err)
	}
	for name := range supplied {
		rec, ok := inputs[name]
		if !ok {
			continue
		}
		rec.Status, rec.Source = manifest.StatusInferred, "human_context"
		inputs[name] = rec
		m.Assumptions = append(m.Assumptions, fmt.Sprintf("%s supplied by a person (context #%d), not captured", name, seq))
	}
	return nil
}
