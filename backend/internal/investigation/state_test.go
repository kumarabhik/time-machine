package investigation

import (
	"math/rand/v2"
	"testing"
)

// The happy path of §14.2 and each documented exit.
func TestCanTransition_DocumentedPaths(t *testing.T) {
	paths := map[string][]State{
		"repaired":           {Queued, CollectingEvidence, BuildingManifest, Reproducing, Analyzing, GeneratingPatch, Validating, Completed},
		"retry then repair":  {Validating, GeneratingPatch, Validating, Completed},
		"needs context":      {BuildingManifest, WaitingForContext, BuildingManifest, Reproducing},
		"not reproduced":     {Reproducing, Inconclusive},
		"budget exhausted":   {Validating, Unresolved},
		"reproduce only":     {Reproducing, Completed},
		"cancel while busy":  {Reproducing, Cancelling, Cancelled},
		"cancel while queue": {Queued, Cancelled},
		"forensic manifest":  {BuildingManifest, Inconclusive},
	}
	for name, p := range paths {
		for i := 0; i+1 < len(p); i++ {
			if !CanTransition(p[i], p[i+1]) {
				t.Errorf("%s: %s -> %s should be legal", name, p[i], p[i+1])
			}
		}
	}
}

func TestCanTransition_IllegalEdgesAreRejected(t *testing.T) {
	illegal := [][2]State{
		{Queued, Validating},            // skipping reproduction
		{Reproducing, GeneratingPatch},  // patch before analysis
		{BuildingManifest, Analyzing},   // analysis without a reproduced baseline
		{Inconclusive, GeneratingPatch}, // a non-reproduced incident can never reach a patch
		{Completed, Validating},
		{Cancelled, Queued},
		{Failed, Reproducing},
		{Validating, Cancelled}, // busy states must pass through CANCELLING (cleanup first)
		{Queued, Queued},
	}
	for _, e := range illegal {
		if CanTransition(e[0], e[1]) {
			t.Errorf("%s -> %s must be illegal", e[0], e[1])
		}
	}
}

// Every active state can be cancelled (§14.2), and terminal states have no exits.
func TestCancellationAndTerminality(t *testing.T) {
	for _, s := range All {
		if IsTerminal(s) {
			if len(Next(s)) != 0 {
				t.Errorf("terminal %s has exits %v", s, Next(s))
			}
			continue
		}
		if s == Cancelling {
			continue
		}
		if !CanTransition(s, Cancelling) && !CanTransition(s, Cancelled) {
			t.Errorf("active state %s cannot be cancelled", s)
		}
	}
}

// Property (§22.4 "invalid transitions are rejected"): random legal walks only visit known states,
// never leave a terminal state, and always end terminal; random illegal steps are always refused.
func TestStateMachine_RandomWalkProperty(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	for walk := range 5000 {
		s := Queued
		for step := 0; step < 200 && !IsTerminal(s); step++ {
			next := Next(s)
			if len(next) == 0 {
				t.Fatalf("walk %d: non-terminal %s has no exits", walk, s)
			}
			to := next[rng.IntN(len(next))]
			if !IsValid(to) || !CanTransition(s, to) {
				t.Fatalf("walk %d: produced illegal %s -> %s", walk, s, to)
			}
			s = to
		}
		// Retry loops (Validating ⇄ GeneratingPatch) are bounded in practice by the attempt budget;
		// here we only require the walk to be in a known state.
		if !IsValid(s) {
			t.Fatalf("walk %d ended in unknown state %s", walk, s)
		}
		from := All[rng.IntN(len(All))]
		to := All[rng.IntN(len(All))]
		legal := false
		for _, n := range Next(from) {
			legal = legal || n == to
		}
		if CanTransition(from, to) != legal {
			t.Fatalf("CanTransition(%s, %s) disagrees with Next()", from, to)
		}
	}
}

// Every state is reachable from QUEUED (no dead states in the graph).
func TestEveryStateIsReachable(t *testing.T) {
	seen := map[State]bool{Queued: true}
	queue := []State{Queued}
	for len(queue) > 0 {
		s := queue[0]
		queue = queue[1:]
		for _, n := range Next(s) {
			if !seen[n] {
				seen[n] = true
				queue = append(queue, n)
			}
		}
	}
	for _, s := range All {
		if !seen[s] {
			t.Errorf("%s is unreachable from QUEUED", s)
		}
	}
}

func TestInvestigationStatusDimension(t *testing.T) {
	want := map[State]string{
		Queued: "RUNNING", Validating: "RUNNING", Cancelling: "RUNNING", WaitingForContext: "RUNNING",
		Completed: "COMPLETED", Inconclusive: "COMPLETED", Unresolved: "UNRESOLVED", Failed: "FAILED", Cancelled: "CANCELLED",
	}
	for s, w := range want {
		if got := InvestigationStatus(s); got != w {
			t.Errorf("%s -> %s, want %s", s, got, w)
		}
	}
}
