package main

import (
	"testing"

	"timemachine/backend/internal/demo"
)

// DEC-063: the API reads the demo policy from the environment and does not start on a value it
// cannot read (fail closed), instead of quietly using a default.
func TestDemoConfig(t *testing.T) {
	get := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	cfg, secure, err := demoConfig(get(nil))
	want := demo.Config{GuestMode: false, KillSwitch: false, Mode: "replay", RunsPerHour: 3, GlobalRunsPerHour: 12, MaxActiveRuns: 2}
	if err != nil || cfg != want || secure {
		t.Fatalf("defaults = %+v secure=%v err=%v", cfg, secure, err)
	}
	cfg, secure, err = demoConfig(get(map[string]string{
		"TM_DEMO_GUEST_MODE": "true", "TM_KILL_SWITCH": "true", "LLM_MODE": "live", "TM_DEMO_RUNS_PER_HOUR": "1",
		"TM_DEMO_GLOBAL_RUNS_PER_HOUR": "1", "TM_DEMO_MAX_ACTIVE_RUNS": "1", "TM_DEMO_COOKIE_SECURE": "true",
	}))
	want = demo.Config{GuestMode: true, KillSwitch: true, Mode: "live", RunsPerHour: 1, GlobalRunsPerHour: 1, MaxActiveRuns: 1}
	if err != nil || cfg != want || !secure {
		t.Fatalf("set = %+v secure=%v err=%v", cfg, secure, err)
	}
	for _, bad := range []map[string]string{
		{"TM_DEMO_GUEST_MODE": "yes"},
		{"TM_KILL_SWITCH": "1"},
		{"TM_DEMO_COOKIE_SECURE": "TRUE "},
		{"TM_DEMO_RUNS_PER_HOUR": "0"},
		{"TM_DEMO_RUNS_PER_HOUR": "-1"},
		{"TM_DEMO_RUNS_PER_HOUR": "2.5"},
		{"TM_DEMO_RUNS_PER_HOUR": "99999999999999999999"},
		{"TM_DEMO_RUNS_PER_HOUR": "13"}, // above the global 12
		{"TM_DEMO_GLOBAL_RUNS_PER_HOUR": "abc"},
		{"TM_DEMO_MAX_ACTIVE_RUNS": "0"},
		{"LLM_MODE": "recorded"},
	} {
		if cfg, _, err := demoConfig(get(bad)); err == nil {
			t.Errorf("%v accepted: %+v", bad, cfg)
		}
	}
}
