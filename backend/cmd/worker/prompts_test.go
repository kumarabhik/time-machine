package main

import "testing"

// The worker picks each role's prompt version from TM_PROMPT_<ROLE> (default v1). A version is
// part of every replay key (§33.14), so a value that is not "<role>/v<n>" stops the worker
// instead of sending requests the agent service would refuse.
func TestPromptVersions(t *testing.T) {
	get := func(m map[string]string) func(string) string {
		return func(k string) string { return m[k] }
	}
	got, err := promptVersions(get(nil))
	if err != nil || got["detective"] != "detective/v1" || got["defense"] != "defense/v1" || got["prosecutor"] != "prosecutor/v1" {
		t.Fatalf("defaults = %v, %v", got, err)
	}
	got, err = promptVersions(get(map[string]string{"TM_PROMPT_DETECTIVE": "detective/v2", "TM_PROMPT_PROSECUTOR": "prosecutor/v2"}))
	if err != nil || got["detective"] != "detective/v2" || got["prosecutor"] != "prosecutor/v2" || got["defense"] != "defense/v1" {
		t.Fatalf("overrides = %v, %v", got, err)
	}
	for _, bad := range []string{"v2", "prosecutor/v2", "detective/2", "detective/v0", "detective/v", "detective/v2 ", "../detective/v2", "detective/v-1"} {
		if _, err := promptVersions(get(map[string]string{"TM_PROMPT_DETECTIVE": bad})); err == nil {
			t.Errorf("TM_PROMPT_DETECTIVE=%q accepted", bad)
		}
	}
}
