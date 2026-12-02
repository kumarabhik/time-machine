package bisect

import (
	"context"
	"errors"
	"fmt"

	"timemachine/backend/internal/manifest"
	"timemachine/backend/internal/project"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/replayengine"
	"timemachine/backend/internal/stages"
)

// EngineReplayer replays as the J07 counterfactual does: the stages' pinned scenario (fixture,
// frozen time, seed, strict mocks) through the replay engine, with only the commit changed. The
// engine's admission limit bounds how many sandboxes run at once.
type EngineReplayer struct {
	Stages *stages.Deps
}

// Replay implements Replayer.
func (e EngineReplayer) Replay(ctx context.Context, reg project.Registration, m manifest.Manifest, l *queue.Lease, commit, runID string) (Observation, error) {
	if e.Stages == nil || e.Stages.Engine == nil {
		return Observation{}, fatal(errors.New("bisect: no replay engine configured"))
	}
	sc, err := e.Stages.Scenario(m, l)
	if err != nil {
		return Observation{}, fatal(err)
	}
	for j := range sc.Steps {
		sc.Steps[j].Request.RequestID = fmt.Sprintf("req_%s_%s", runID, sc.Steps[j].ID)
	}
	out, err := e.Stages.Engine.ReplayScenario(ctx, reg, commit, nil, runID, int(l.Token), sc)
	if errors.Is(err, replayengine.ErrScenario) {
		return Observation{}, fatal(err)
	}
	if err != nil {
		return Observation{}, err
	}
	return Observation{Signature: out.Signature, Incomplete: out.Incomplete}, nil
}
