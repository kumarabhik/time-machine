package main

import "testing"

// DEC-062: the worker reads LLM_MODE (default replay) and an optional LLM_MODE_<ROLE> per role, so
// a capture run can replay the stored Detective and call the Defense and Prosecutor live. A value
// other than live or replay stops the worker (fail closed) instead of sending a mode the agent
// service would refuse.
func TestLLMModes(t *testing.T) {
	get := func(m map[string]string) func(string) string {
		return func(k string) string { return m[k] }
	}
	cases := []struct {
		name string
		env  map[string]string
		want map[string]string
	}{
		{"default is replay", nil, map[string]string{"detective": "replay", "defense": "replay", "prosecutor": "replay"}},
		{"LLM_MODE sets every role", map[string]string{"LLM_MODE": "live"}, map[string]string{"detective": "live", "defense": "live", "prosecutor": "live"}},
		{"a role overrides LLM_MODE", map[string]string{"LLM_MODE": "live", "LLM_MODE_DETECTIVE": "replay"},
			map[string]string{"detective": "replay", "defense": "live", "prosecutor": "live"}},
		{"roles override the default", map[string]string{"LLM_MODE_DEFENSE": "live", "LLM_MODE_PROSECUTOR": "live"},
			map[string]string{"detective": "replay", "defense": "live", "prosecutor": "live"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := llmModes(get(tc.env))
			if err != nil {
				t.Fatal(err)
			}
			for role, want := range tc.want {
				if got[role] != want {
					t.Errorf("%s = %q, want %q (all: %v)", role, got[role], want, got)
				}
			}
			if len(got) != 3 {
				t.Errorf("modes = %v, want exactly the 3 roles", got)
			}
		})
	}
	for _, key := range []string{"LLM_MODE", "LLM_MODE_DETECTIVE", "LLM_MODE_DEFENSE", "LLM_MODE_PROSECUTOR"} {
		for _, bad := range []string{"LIVE", "Replay", "record", "live ", " replay", "mixed", "0"} {
			if got, err := llmModes(get(map[string]string{key: bad})); err == nil {
				t.Errorf("%s=%q accepted: %v", key, bad, got)
			}
		}
	}
}
