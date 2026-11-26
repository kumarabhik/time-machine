package sandbox

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

// ErrAdmission means a sandbox slot was not granted before the context ended. The trial reports
// it as a budget stop (§33.15): partial evidence is kept and nothing is implied about the patch.
var ErrAdmission = errors.New("sandbox: admission refused")

// DefaultPerInvestigation is the v1 cap on concurrent sandboxes per investigation (§33.8, §33.15).
const DefaultPerInvestigation = 2

// Admission is the worker's global admission control (roadmap S07): at most Global sandboxes at
// once, and at most PerInvestigation for any one investigation. v1 has one worker (PD-01), so an
// in-process limiter is the whole picture.
type Admission struct {
	global, perInv int

	mu      sync.Mutex
	inUse   int
	byInv   map[string]int
	changed chan struct{} // closed and replaced on every release
}

// NewAdmission returns a limiter with the given caps (each at least 1).
func NewAdmission(global, perInvestigation int) *Admission {
	return &Admission{
		global:  max(global, 1),
		perInv:  max(perInvestigation, 1),
		byInv:   map[string]int{},
		changed: make(chan struct{}),
	}
}

// Acquire waits for a slot for investigation and returns its release function (safe to call
// more than once).
func (a *Admission) Acquire(ctx context.Context, investigation string) (release func(), err error) {
	if investigation == "" {
		return nil, fmt.Errorf("%w: no investigation id", ErrAdmission)
	}
	for {
		a.mu.Lock()
		if a.inUse < a.global && a.byInv[investigation] < a.perInv {
			a.inUse++
			a.byInv[investigation]++
			a.mu.Unlock()
			var once sync.Once
			return func() { once.Do(func() { a.release(investigation) }) }, nil
		}
		wait := a.changed
		a.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("%w: %s: %v", ErrAdmission, investigation, ctx.Err())
		case <-wait:
		}
	}
}

func (a *Admission) release(investigation string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.inUse--
	if a.byInv[investigation]--; a.byInv[investigation] <= 0 {
		delete(a.byInv, investigation)
	}
	close(a.changed)
	a.changed = make(chan struct{})
}

// InUse reports the slots held globally and by one investigation.
func (a *Admission) InUse(investigation string) (global, perInvestigation int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.inUse, a.byInv[investigation]
}
