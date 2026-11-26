package stages_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"timemachine/backend/internal/manifest"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/stages"
	"timemachine/backend/internal/storage"
)

const gatewayFixture = "demo/fixtures/mocks/payment_gateway-ok-v1.json"

func repoRootDir(t *testing.T) string {
	t.Helper()
	r, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func gatewayDigest(t *testing.T, root string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(gatewayFixture)))
	if err != nil {
		t.Fatal(err)
	}
	return storage.Digest(b)
}

// RQ-1 (Kiro): the trial builds the original scenario and mocks exactly as the baseline does,
// through the exported Deps.Scenario and Deps.MockPlan.
func TestMockPlanIsExportedAndFailsClosed(t *testing.T) {
	root := repoRootDir(t)
	d := &stages.Deps{RepoRoot: root}

	plan, err := d.MockPlan(manifest.Manifest{})
	if err != nil || plan != nil {
		t.Fatalf("no dependencies: plan %v err %v; want no plan (every dependency unreachable)", plan, err)
	}

	ok := manifest.Manifest{Dependencies: []manifest.Dependency{{Name: "payment_gateway", Mode: "recorded-mock",
		FixtureRef: gatewayFixture, FixtureDigest: gatewayDigest(t, root)}}}
	plan, err = d.MockPlan(ok)
	if err != nil || plan == nil || len(plan.Dependencies) != 1 || plan.Dependencies[0].Name != "payment_gateway" {
		t.Fatalf("plan %+v err %v", plan, err)
	}

	for name, mut := range map[string]func(*manifest.Dependency){
		"digest mismatch": func(dep *manifest.Dependency) { dep.FixtureDigest = "sha256:" + strings.Repeat("0", 64) },
		"wrong name":      func(dep *manifest.Dependency) { dep.Name = "email" },
		"missing file":    func(dep *manifest.Dependency) { dep.FixtureRef = "demo/fixtures/mocks/nope.json" },
	} {
		m := ok
		m.Dependencies = []manifest.Dependency{ok.Dependencies[0]}
		mut(&m.Dependencies[0])
		if _, err := d.MockPlan(m); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestScenarioIsExported(t *testing.T) {
	root := repoRootDir(t)
	d := &stages.Deps{RepoRoot: root}
	m := manifest.Manifest{
		Scenario: manifest.Scenario{ScenarioID: "s", FailingStep: "s1", Steps: []manifest.Step{
			{StepID: "s1", Request: manifest.HTTPRequest{Method: "POST", Path: "/api/payments", Query: map[string]string{"b": "2", "a": "1"}}},
		}},
		Dependencies: []manifest.Dependency{{Name: "payment_gateway", FixtureRef: gatewayFixture, FixtureDigest: gatewayDigest(t, root)}},
	}
	m.ExpectedFailure.StrictSignature.Operation = "POST /api/payments"
	sc, err := d.Scenario(m, &queue.Lease{JobID: "job_1", InvestigationID: "inv_1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(sc.Steps) != 1 || sc.Steps[0].Request.Path != "/api/payments?a=1&b=2" || sc.Steps[0].Request.RequestID != "req_job_1_s1" ||
		sc.Investigation != "inv_1" || sc.Mocks == nil {
		t.Fatalf("scenario %+v", sc)
	}
}
