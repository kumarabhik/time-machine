package project

import (
	"path/filepath"
	"testing"
)

// DEC-048: the demo registration declares its driver's idle re-check, and the Go type reads it.
// A reused sandbox waits on this value after every database swap (ERR-038).
func TestDemoRegistrationDeclaresIdleRecheck(t *testing.T) {
	regs, err := LoadRegistrations(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range regs {
		if r.Service != "payment-service" {
			continue
		}
		if r.Database.IdleRecheckMS != 1000 {
			t.Fatalf("payment-service idle_recheck_ms = %d, want 1000", r.Database.IdleRecheckMS)
		}
		return
	}
	t.Fatal("payment-service registration not found")
}
