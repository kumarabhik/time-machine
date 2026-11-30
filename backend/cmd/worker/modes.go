package main

import (
	"fmt"
	"strings"
)

// llmModes reads each role's LLM mode: LLM_MODE_<ROLE> if set, else LLM_MODE, else replay. Each
// call sends its role's mode, so a capture run can replay the stored Detective and call the
// Defense and Prosecutor live; the mode is not part of the replay key (DEC-062). Any value other
// than live or replay stops the worker.
func llmModes(getenv func(string) string) (map[string]string, error) {
	base := getenv("LLM_MODE")
	if base == "" {
		base = "replay"
	}
	if base != "live" && base != "replay" {
		return nil, fmt.Errorf("LLM_MODE must be live or replay, got %q", base)
	}
	out := map[string]string{}
	for _, role := range []string{"detective", "defense", "prosecutor"} {
		key := "LLM_MODE_" + strings.ToUpper(role)
		m := getenv(key)
		if m == "" {
			m = base
		}
		if m != "live" && m != "replay" {
			return nil, fmt.Errorf("%s must be live or replay, got %q", key, m)
		}
		out[role] = m
	}
	return out, nil
}
