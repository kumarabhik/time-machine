package replayengine

import (
	"testing"

	"timemachine/backend/internal/mockrec"
	"timemachine/backend/internal/project"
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
