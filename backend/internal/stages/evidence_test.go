package stages_test

import (
	"strings"
	"testing"

	"timemachine/backend/internal/stages"
)

// ERR-033 (review F-7, R07): two baseline replays of the same incident differ only in what was
// measured (latency, phase timings, which clone and image tag served them). The Detective's
// replay_observation evidence must be identical for both, or every investigation gets a new
// replay key and no recording is ever found.
func TestStableObservationDropsMeasurements(t *testing.T) {
	run1 := `{"image":"tm-app:f7f87e940252-base-52fe4b53167f","match":{"status":"MATCHED"},
		"steps":[{"id":"s1","status":500,"transport":"response","latency_ms":117}],
		"incomplete":"","warm_clone":true,"timings":[{"Phase":"build","Duration":75692}]}`
	run2 := `{"image":"tm-app:f7f87e940252-base-0000aaaa1111","match":{"status":"MATCHED"},
		"steps":[{"id":"s1","status":500,"transport":"response","latency_ms":158}],
		"incomplete":"","warm_clone":false,"timings":[{"Phase":"build","Duration":86541}]}`
	a, err := stages.StableObservation([]byte(run1))
	if err != nil {
		t.Fatal(err)
	}
	b, err := stages.StableObservation([]byte(run2))
	if err != nil {
		t.Fatal(err)
	}
	if a != b {
		t.Fatalf("same outcome, different evidence:\n%s\n%s", a, b)
	}
	for _, gone := range []string{"latency_ms", "timings", "warm_clone", "image"} {
		if strings.Contains(a, gone) {
			t.Errorf("%s still in the evidence: %s", gone, a)
		}
	}
	// What was observed stays: a different status is different evidence.
	c, err := stages.StableObservation([]byte(strings.Replace(run1, `"status":500`, `"status":422`, 1)))
	if err != nil {
		t.Fatal(err)
	}
	if c == a || !strings.Contains(a, `"status":500`) || !strings.Contains(a, "MATCHED") {
		t.Fatalf("observed facts lost: %s / %s", a, c)
	}
	if _, err := stages.StableObservation([]byte("not json")); err == nil {
		t.Fatal("malformed outcome accepted")
	}
}
