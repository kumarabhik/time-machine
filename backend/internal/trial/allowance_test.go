package trial

import (
	"testing"

	"timemachine/backend/internal/agentclient"
)

// ERR-057 (§35.5): a Defense or Prosecutor call that spends its whole allowance is a budget stop:
// the stage returns no error (so the job is not retried), the investigation is UNRESOLVED and the
// error event names provider_requests. RES-090 ended FAILED after 3 identical retries.
func TestAgents_AnAllowanceSpentByTheServiceStopsTheInvestigationUnresolved(t *testing.T) {
	for _, role := range []string{"defense", "prosecutor"} {
		t.Run(role, func(t *testing.T) {
			fx := newFixture(t)
			stage := StageDefense
			if role == "prosecutor" {
				fx.mustStage(StageDefense)
				stage = StageProsecute
			}
			fx.agents.Err = map[string]error{role: &agentclient.ServiceError{Code: "PROVIDER_REQUEST_CAP_REACHED", Message: "Provider request allowance was exhausted."}}
			fx.mustStage(stage)
			if fx.status() != "UNRESOLVED" {
				t.Errorf("status = %s, want UNRESOLVED", fx.status())
			}
			e := fx.events("error")
			if len(e) != 1 || e[0]["kind"] != "budget" || e[0]["resource"] != "provider_requests" {
				t.Errorf("error events = %v", e)
			}
			if n := len(fx.agents.callsOf(role)); n != 1 {
				t.Errorf("%d calls, want 1", n)
			}
		})
	}
}
