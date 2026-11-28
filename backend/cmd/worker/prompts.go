package main

import (
	"fmt"
	"regexp"
	"strings"
)

// promptVersion is "<role>/v<n>" with n >= 1, the agent-io prompt_version pattern (DEC-033).
var promptVersionRe = regexp.MustCompile(`^(detective|defense|prosecutor)/v[1-9][0-9]*$`)

// promptVersions reads each role's prompt version from TM_PROMPT_<ROLE>, default v1. The version
// is part of every replay key (§33.14): a new prompt text needs a new version, and recordings made
// with one version are never served for another (RES-081).
func promptVersions(getenv func(string) string) (map[string]string, error) {
	out := map[string]string{}
	for _, role := range []string{"detective", "defense", "prosecutor"} {
		v := getenv("TM_PROMPT_" + strings.ToUpper(role))
		if v == "" {
			v = role + "/v1"
		}
		m := promptVersionRe.FindStringSubmatch(v)
		if m == nil || m[1] != role {
			return nil, fmt.Errorf("TM_PROMPT_%s must be %s/v<n> with n >= 1, got %q", strings.ToUpper(role), role, v)
		}
		out[role] = v
	}
	return out, nil
}
