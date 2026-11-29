package trial

import (
	"encoding/json"
	"strings"

	"timemachine/backend/internal/manifest"
)

// setupStepPrefix is the step id prefix the service schema requires of registered setup steps
// (contracts/service.schema.json, DEC-058).
const setupStepPrefix = "setup_"

// RouteSetupOf returns the route's setup steps as the Prosecutor request's route_setup object
// (contracts/agent-io.schema.json RouteSetup, DEC-060), or nil when there are none. It reads the
// pinned manifest, never the live registration, so the Prosecutor sees what the baseline ran.
// Only steps before the captured one count; the captured request is never part of it.
func RouteSetupOf(m manifest.Manifest) map[string]any {
	var steps []map[string]any
	for _, s := range m.Scenario.Steps {
		if s.StepID == m.Scenario.FailingStep {
			break
		}
		if !strings.HasPrefix(s.StepID, setupStepPrefix) {
			continue
		}
		req := map[string]any{"method": s.Request.Method, "path": s.Request.Path}
		if len(s.Request.Headers) > 0 {
			req["headers"] = s.Request.Headers
		}
		if len(s.Request.Body) > 0 {
			req["body"] = json.RawMessage(s.Request.Body)
		}
		step := map[string]any{"step_id": s.StepID, "request": req}
		if len(s.Save) > 0 {
			step["save"] = s.Save
		}
		steps = append(steps, step)
	}
	if len(steps) == 0 {
		return nil
	}
	return map[string]any{"steps": steps}
}
