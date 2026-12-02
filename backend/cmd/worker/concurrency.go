package main

import (
	"fmt"
	"strconv"

	"timemachine/backend/internal/worker"
)

// workerConcurrency reads TM_WORKER_CONCURRENCY: the number of claim loops, 1 to
// worker.MaxConcurrency; empty is 1 (P2-23).
func workerConcurrency(v string) (int, error) {
	if v == "" {
		return 1, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > worker.MaxConcurrency {
		return 0, fmt.Errorf("TM_WORKER_CONCURRENCY must be an integer from 1 to %d, got %q", worker.MaxConcurrency, v)
	}
	return n, nil
}
