package replayengine

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"timemachine/backend/internal/mockrec"
	"timemachine/backend/internal/project"
	"timemachine/backend/internal/sandbox"
)

func gatewayRegistration() project.Registration {
	var reg project.Registration
	reg.Dependencies = []project.Dependency{{Name: "payment_gateway", EnvVar: "GATEWAY_URL", Operations: map[string]string{"charge": "POST /v1/charges"}}}
	return reg
}

func TestTrustedPlanTakesOperationsFromRegistration(t *testing.T) {
	in := mockrec.Plan{Dependencies: []mockrec.Dependency{{
		Name:       "payment_gateway",
		Operations: map[string]string{"charge": "POST /anything-the-case-says"},
		Fixtures:   []mockrec.Fixture{{Operation: "charge", Response: mockrec.Response{Status: 200}}},
	}}}
	p, err := trustedPlan(gatewayRegistration(), in)
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Dependencies[0].Operations["charge"]; got != "POST /v1/charges" {
		t.Fatalf("operation = %q; the case must not redefine operations", got)
	}
	if len(p.Dependencies[0].Fixtures) != 1 {
		t.Fatalf("fixtures lost: %+v", p)
	}
}

func TestTrustedPlanMocksEveryRegisteredDependency(t *testing.T) {
	p, err := trustedPlan(gatewayRegistration(), mockrec.Plan{})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Dependencies) != 1 || len(p.Dependencies[0].Fixtures) != 0 {
		t.Fatalf("plan = %+v; a dependency without fixtures must still be mocked (every call unexpected)", p)
	}
}

func TestTrustedPlanRefusesUnregisteredDependency(t *testing.T) {
	in := mockrec.Plan{Dependencies: []mockrec.Dependency{{Name: "email"}}}
	if _, err := trustedPlan(gatewayRegistration(), in); err == nil {
		t.Fatal("fixtures for an unregistered dependency accepted")
	}
}

// S07: with admission on, a replay without an investigation, or past the cap, starts nothing.
func TestReplayRequiresAdmission(t *testing.T) {
	e := &Engine{Docker: sandbox.Docker{Bin: "docker-must-not-be-called"}, Admission: sandbox.NewAdmission(4, 1)}
	if _, err := e.Replay(context.Background(), project.Registration{}, strings.Repeat("a", 40), nil, "r1", 1, Case{}); !errors.Is(err, sandbox.ErrAdmission) {
		t.Fatalf("no investigation: err = %v, want ErrAdmission", err)
	}
	hold, err := e.Admission.Acquire(context.Background(), "inv1")
	if err != nil {
		t.Fatal(err)
	}
	defer hold()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := e.Replay(ctx, project.Registration{}, strings.Repeat("a", 40), nil, "r2", 1, Case{Investigation: "inv1"}); !errors.Is(err, sandbox.ErrAdmission) {
		t.Fatalf("over cap: err = %v, want ErrAdmission", err)
	}
}
