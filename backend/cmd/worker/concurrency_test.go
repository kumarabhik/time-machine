package main

import "testing"

// P2-23: TM_WORKER_CONCURRENCY is 1 to 8 claim loops; empty means 1; anything else stops the worker
// at startup instead of running with a guessed value.
func TestWorkerConcurrencyFromEnv(t *testing.T) {
	for v, want := range map[string]int{"": 1, "1": 1, "2": 2, "8": 8} {
		got, err := workerConcurrency(v)
		if err != nil || got != want {
			t.Errorf("%q: %d, %v; want %d", v, got, err, want)
		}
	}
	for _, bad := range []string{"0", "-1", "9", "2.5", "two", " 2", "99999999999999999999"} {
		if got, err := workerConcurrency(bad); err == nil {
			t.Errorf("%q accepted as %d", bad, got)
		}
	}
}
