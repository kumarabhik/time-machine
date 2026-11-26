package storage

import (
	"regexp"
	"testing"
)

func TestStableID(t *testing.T) {
	a := StableID("inc", "prj_1", "svc_1", "production", "fp")
	if a != StableID("inc", "prj_1", "svc_1", "production", "fp") {
		t.Fatal("not stable")
	}
	if !regexp.MustCompile(`^inc_[0-9a-f]{16}$`).MatchString(a) {
		t.Fatalf("format %q", a)
	}
	distinct := []string{
		a,
		StableID("inc", "prj_2", "svc_1", "production", "fp"),
		StableID("evt", "prj_1", "svc_1", "production", "fp"),
		StableID("inc", "ab", "c"),
		StableID("inc", "a", "bc"),
	}
	seen := map[string]bool{}
	for _, id := range distinct {
		if seen[id] {
			t.Fatalf("collision: %s", id)
		}
		seen[id] = true
	}
}
