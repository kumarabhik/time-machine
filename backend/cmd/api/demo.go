package main

import (
	"fmt"
	"strconv"

	"timemachine/backend/internal/demo"
)

// demoConfig reads the guest demo policy (DEC-063) from the environment. Booleans are "true" or
// "false"; limits are integers that demo.Config.Validate accepts. Anything else is an error, so
// the API does not start with a policy it could not read.
func demoConfig(getenv func(string) string) (demo.Config, bool, error) {
	var cfg demo.Config
	var secure bool
	for _, b := range []struct {
		key string
		dst *bool
	}{
		{"TM_DEMO_GUEST_MODE", &cfg.GuestMode}, {"TM_KILL_SWITCH", &cfg.KillSwitch}, {"TM_DEMO_COOKIE_SECURE", &secure},
	} {
		switch v := getenv(b.key); v {
		case "", "false":
		case "true":
			*b.dst = true
		default:
			return demo.Config{}, false, fmt.Errorf("%s must be true or false, got %q", b.key, v)
		}
	}
	for _, n := range []struct {
		key string
		def int
		dst *int
	}{
		{"TM_DEMO_RUNS_PER_HOUR", 3, &cfg.RunsPerHour},
		{"TM_DEMO_GLOBAL_RUNS_PER_HOUR", 12, &cfg.GlobalRunsPerHour},
		{"TM_DEMO_MAX_ACTIVE_RUNS", 2, &cfg.MaxActiveRuns},
	} {
		*n.dst = n.def
		if v := getenv(n.key); v != "" {
			i, err := strconv.Atoi(v)
			if err != nil {
				return demo.Config{}, false, fmt.Errorf("%s must be an integer, got %q", n.key, v)
			}
			*n.dst = i
		}
	}
	cfg.Mode = getenv("LLM_MODE")
	if cfg.Mode == "" {
		cfg.Mode = "replay"
	}
	if err := cfg.Validate(); err != nil {
		return demo.Config{}, false, err
	}
	return cfg, secure, nil
}
