package trial

// DEC-060 (ERR-050): the Prosecutor request carries the route's setup steps, taken from the
// pinned manifest, so its cases create the state they act on. A route without setup sends no
// route_setup at all, which keeps every existing replay key unchanged.

import (
	"encoding/json"
	"strings"
	"testing"

	"timemachine/backend/internal/manifest"
)

func TestProsecute_TheRequestCarriesTheRouteSetupFromTheManifest(t *testing.T) {
	fx := newFixtureWith(t, func(m *manifest.Manifest) {
		m.Scenario.Steps = []manifest.Step{
			{StepID: "setup_make", Request: manifest.HTTPRequest{Method: "POST", Path: "/api/things",
				Headers: map[string]string{"Content-Type": "application/json"}, Body: json.RawMessage(`{"n":5}`)},
				Save: map[string]string{"thing_id": "/thing_id"}},
			{StepID: "setup_touch", Request: manifest.HTTPRequest{Method: "POST", Path: "/api/things/${thing_id}/touch"}},
			{StepID: "s1", Request: manifest.HTTPRequest{Method: "POST", Path: "/api/things", Body: json.RawMessage(`{"n":0}`)}},
		}
	})
	fx.mustStage(StageDefense)
	fx.mustStage(StageProsecute)
	f := fields(t, fx.agents.callsOf("prosecutor")[0])
	raw, ok := f["route_setup"]
	if !ok {
		t.Fatal("the Prosecutor request has no route_setup")
	}
	var got struct {
		Steps []struct {
			StepID  string `json:"step_id"`
			Request struct {
				Method  string            `json:"method"`
				Path    string            `json:"path"`
				Headers map[string]string `json:"headers"`
				Body    json.RawMessage   `json:"body"`
			} `json:"request"`
			Save map[string]string `json:"save"`
		} `json:"steps"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("route_setup = %s: %v", raw, err)
	}
	if len(got.Steps) != 2 || got.Steps[0].StepID != "setup_make" || got.Steps[1].StepID != "setup_touch" {
		t.Fatalf("route_setup steps = %s, want the two setup steps in order and not the failing step", raw)
	}
	if got.Steps[0].Request.Path != "/api/things" || string(got.Steps[0].Request.Body) != `{"n":5}` || got.Steps[0].Save["thing_id"] != "/thing_id" {
		t.Errorf("first setup step = %+v", got.Steps[0])
	}
	if strings.Contains(string(raw), `"n":0`) {
		t.Errorf("route_setup holds the captured request: %s", raw)
	}
}

func TestProsecute_ARouteWithoutSetupSendsNoRouteSetup(t *testing.T) {
	fx := newFixture(t)
	fx.mustStage(StageDefense)
	fx.mustStage(StageProsecute)
	if _, ok := fields(t, fx.agents.callsOf("prosecutor")[0])["route_setup"]; ok {
		t.Error("route_setup is present for a route with no setup; absent keeps the replay key unchanged")
	}
}

func TestRouteSetupOf_OnlySetupStepsBeforeTheFailingStepCount(t *testing.T) {
	step := func(id string) manifest.Step {
		return manifest.Step{StepID: id, Request: manifest.HTTPRequest{Method: "GET", Path: "/x"}}
	}
	tests := []struct {
		name    string
		m       manifest.Scenario
		wantIDs []string
	}{
		{"no steps", manifest.Scenario{}, nil},
		{"only the failing step", manifest.Scenario{FailingStep: "s1", Steps: []manifest.Step{step("s1")}}, nil},
		{"a setup step before it", manifest.Scenario{FailingStep: "s1", Steps: []manifest.Step{step("setup_a"), step("s1")}}, []string{"setup_a"}},
		{"a step after the failing step is not setup", manifest.Scenario{FailingStep: "s1", Steps: []manifest.Step{step("setup_a"), step("s1"), step("setup_late")}}, []string{"setup_a"}},
		{"a non-setup step before it is skipped", manifest.Scenario{FailingStep: "s2", Steps: []manifest.Step{step("s1"), step("setup_a"), step("s2")}}, []string{"setup_a"}},
		{"no failing step named: the last step is the captured one", manifest.Scenario{Steps: []manifest.Step{step("setup_a"), step("s1")}}, []string{"setup_a"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := RouteSetupOf(manifest.Manifest{Scenario: tc.m})
			if len(tc.wantIDs) == 0 {
				if got != nil {
					t.Fatalf("got %v, want nil", got)
				}
				return
			}
			steps, _ := got["steps"].([]map[string]any)
			var ids []string
			for _, s := range steps {
				ids = append(ids, s["step_id"].(string))
			}
			if strings.Join(ids, ",") != strings.Join(tc.wantIDs, ",") {
				t.Errorf("steps = %v, want %v", ids, tc.wantIDs)
			}
		})
	}
}
