package trial

import "testing"

// DEC-062: each call sends its own role's mode. A role with no entry in Modes uses LLMMode, so a
// worker that sets no per-role mode behaves as before.
func TestCallAgent_SendsEachRolesMode(t *testing.T) {
	cases := []struct {
		name                     string
		mode                     string
		modes                    map[string]string
		wantDefense, wantProsecu string
	}{
		{"no per-role modes", "replay", nil, "replay", "replay"},
		{"Defense and Prosecutor live", "replay", map[string]string{"defense": "live", "prosecutor": "live"}, "live", "live"},
		{"only the Prosecutor overridden", "live", map[string]string{"prosecutor": "replay"}, "live", "replay"},
		{"an entry for another role changes nothing", "replay", map[string]string{"detective": "live"}, "replay", "replay"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := newFixture(t)
			fx.cfg.Agent.LLMMode = tc.mode
			fx.cfg.Agent.Modes = tc.modes
			fx.build()
			fx.mustStage(StageDefense)
			fx.mustStage(StageProsecute)
			d, p := fx.agents.callsOf("defense"), fx.agents.callsOf("prosecutor")
			if len(d) != 1 || len(p) != 1 {
				t.Fatalf("%d Defense and %d Prosecutor calls, want 1 each", len(d), len(p))
			}
			if d[0].Mode != tc.wantDefense {
				t.Errorf("Defense mode = %q, want %q", d[0].Mode, tc.wantDefense)
			}
			if p[0].Mode != tc.wantProsecu {
				t.Errorf("Prosecutor mode = %q, want %q", p[0].Mode, tc.wantProsecu)
			}
		})
	}
}
