package queue_test

import (
	"testing"

	"timemachine/backend/internal/queue"
)

// A side job never owns the investigation: spending its attempts fails the job and nothing else.
func TestIsSideJob(t *testing.T) {
	for jobType, want := range map[string]bool{
		queue.JobBranch: true, queue.JobBisect: true, queue.JobReproTrial: true, queue.JobMutation: true,
		"trial": false, "reproduce": false, "": false, "mutation": false,
	} {
		if got := queue.IsSideJob(jobType); got != want {
			t.Errorf("IsSideJob(%q) = %v, want %v", jobType, got, want)
		}
	}
}
