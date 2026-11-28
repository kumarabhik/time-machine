package judge

// Spec task 7 (J05), R6.15: the verdict document carries `scope` and `certificate`, which the
// report and the PDF read. Also R1 FC-04: "the verdict SHALL name the policy and the scope it
// holds in". The certificate must validate against verdict.schema.json#/$defs/Certificate.

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

func certificateSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "contracts", "verdict.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	c.AssertFormat()
	if err := c.AddResource("verdict.schema.json", doc); err != nil {
		t.Fatal(err)
	}
	s, err := c.Compile("verdict.schema.json#/$defs/Certificate")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func validCertificate(t *testing.T, c Certificate) {
	t.Helper()
	b, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if err := certificateSchema(t).Validate(inst); err != nil {
		t.Errorf("certificate violates the schema: %v\n%s", err, b)
	}
}

func TestCertificate_ValidatesForEveryVerdict(t *testing.T) {
	worlds := map[string]func(*Input){
		"proven":    nil,
		"mitigated": func(in *Input) { in.Hypotheses = nil },
		"guilty":    func(in *Input) { patchRuns(in, inCase("PT1"), func(o *O) { respond(o, 403, errBody("FORBIDDEN")) }) },
		"unproven":  func(in *Input) { in.Reproduction = "AMBIGUOUS" },
		"rejected patch": func(in *Input) {
			rejectedBeforeSandbox(in, "go.mod", "build file is not editable")
		},
	}
	for name, mutate := range worlds {
		t.Run(name, func(t *testing.T) {
			r := evaluateWorld(t, createWorld(t, 422), mutate)
			if r.Verdict.Verdict == "" {
				t.Fatal("no verdict")
			}
			c := CertificateOf(r.Verdict, "payment-service", "POST /api/payments", nil)
			validCertificate(t, c)
			if c.ProductionDeployment != "not performed" {
				t.Errorf("production_deployment = %q: nothing is ever deployed", c.ProductionDeployment)
			}
			if c.Verdict != r.Verdict.Verdict || c.InvestigationID != r.Verdict.InvestigationID {
				t.Errorf("the certificate must say what the verdict says: %+v", c)
			}
			if c.PolicyName != r.Verdict.Policy.Name || c.PolicyName == "" {
				t.Errorf("policy_name = %q", c.PolicyName)
			}
		})
	}
}

func TestCertificate_CopiesTheEvidenceOfTheVerdict(t *testing.T) {
	r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
		patchRuns(in, inCase("P4"), func(o *O) { respond(o, 401, errBody("UNAUTHORIZED")) })
		in.Patch.ForbiddenEdits = []string{"go.mod"}
	})
	c := CertificateOf(r.Verdict, "payment-service", "POST /api/payments", nil)
	for name, ch := range r.Verdict.Checks {
		if c.ContractChecks[name] != ch.State {
			t.Errorf("check %s = %q in the certificate, %q in the verdict", name, c.ContractChecks[name], ch.State)
		}
	}
	if len(c.ContractChecks) != 12 {
		t.Errorf("%d checks in the certificate, want all 12", len(c.ContractChecks))
	}
	if c.BaselineMatch != "MATCHED" || c.Fidelity != "HIGH" || c.CausalConfidence != "EXPERIMENTALLY_SUPPORTED" {
		t.Errorf("dimensions: %+v", c)
	}
	if !slices.Equal(c.ForbiddenEdits, []string{"go.mod"}) {
		t.Errorf("forbidden edits = %v", c.ForbiddenEdits)
	}
	if c.Counts.Protected.Total != 2 || c.Counts.AdversarialAccepted.Total != 6 || c.Counts.Holdouts.Total != 3 {
		t.Errorf("counts = %+v", c.Counts)
	}
	if c.Hashes["manifest"] == nil || *c.Hashes["manifest"] != r.Verdict.Hashes.ManifestHash {
		t.Errorf("manifest hash = %v", c.Hashes["manifest"])
	}
	if c.Hashes["patch"] == nil || *c.Hashes["patch"] != *r.Verdict.Hashes.PatchHash {
		t.Errorf("patch hash = %v", c.Hashes["patch"])
	}
	for _, k := range []string{"manifest", "contract", "test_set", "patch", "tree", "image"} {
		if _, ok := c.Hashes[k]; !ok {
			t.Errorf("hashes lacks %q", k)
		}
	}
	t.Run("a hash that does not exist is null, never an empty string", func(t *testing.T) {
		r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
			rejectedBeforeSandbox(in, "go.mod", "x")
			in.Patch.PatchHash, in.Patch.TreeHash = "", ""
		})
		c := CertificateOf(r.Verdict, "payment-service", "POST /api/payments", nil)
		if c.Hashes["patch"] != nil || c.Hashes["tree"] != nil {
			t.Errorf("patch and tree hashes must be null: %v %v", c.Hashes["patch"], c.Hashes["tree"])
		}
	})
}

func TestScope_NamesWhatTheVerdictHoldsIn(t *testing.T) {
	const svc, route = "payment-service", "POST /api/payments"
	t.Run("PROVEN within stated scope", func(t *testing.T) {
		r := evaluateWorld(t, createWorld(t, 422), nil)
		s := ScopeOf(r.Verdict, svc, route)
		for _, want := range []string{"PROVEN within stated scope", svc, route, "full", "2 protected", "6 adversarial", "3 holdout", "3 times", "fresh database", "not deployed"} {
			if !strings.Contains(s, want) {
				t.Errorf("scope %q does not mention %q", s, want)
			}
		}
		if !strings.Contains(s, "experimentally supported") {
			t.Errorf("a PROVEN scope says the cause is experimentally supported: %q", s)
		}
	})
	t.Run("a policy version already written with a v is not doubled", func(t *testing.T) {
		r := evaluateWorld(t, createWorld(t, 422), func(in *Input) { in.Policy.Version = "v3.1" })
		s := ScopeOf(r.Verdict, svc, route)
		if !strings.Contains(s, "policy full v3.1") || strings.Contains(s, "vv3.1") {
			t.Errorf("scope = %q", s)
		}
	})
	t.Run("a disclosed weaker policy says so", func(t *testing.T) {
		r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
			in.Policy = PolicyFor(false, "pol_2", "1")
			in.Pins.Holdout = false
			in.Cases = slices.DeleteFunc(in.Cases, func(c Case) bool { return c.Suite == SuiteHoldout })
			in.Runs = slices.DeleteFunc(in.Runs, func(r Run) bool { return r.Suite == SuiteHoldout })
		})
		s := ScopeOf(r.Verdict, svc, route)
		if !strings.Contains(s, "visible-only") || !strings.Contains(s, "no sealed holdouts") {
			t.Errorf("scope %q must disclose the weaker policy", s)
		}
	})
	t.Run("MITIGATED says the cause is not confirmed", func(t *testing.T) {
		r := evaluateWorld(t, createWorld(t, 422), func(in *Input) { in.Hypotheses = nil })
		s := ScopeOf(r.Verdict, svc, route)
		if !strings.HasPrefix(s, "MITIGATED") || !strings.Contains(s, "not experimentally") {
			t.Errorf("scope = %q", s)
		}
	})
	t.Run("GUILTY and UNPROVEN claim no scope and name the checks that did not pass", func(t *testing.T) {
		guilty := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
			patchRuns(in, inCase("PT1"), func(o *O) { respond(o, 403, errBody("FORBIDDEN")) })
		})
		s := ScopeOf(guilty.Verdict, svc, route)
		if strings.Contains(s, "within stated scope") || !strings.HasPrefix(s, "GUILTY") || !strings.Contains(s, "protected_suite") {
			t.Errorf("guilty scope = %q", s)
		}
		unproven := evaluateWorld(t, createWorld(t, 422), func(in *Input) { in.Reproduction = "AMBIGUOUS" })
		s = ScopeOf(unproven.Verdict, svc, route)
		if strings.Contains(s, "within stated scope") || !strings.HasPrefix(s, "UNPROVEN") || !strings.Contains(s, "baseline_matched") {
			t.Errorf("unproven scope = %q", s)
		}
	})
	t.Run("the scope never names a holdout case", func(t *testing.T) {
		r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
			patchRuns(in, inCase("H1", "H2"), func(o *O) { respond(o, 500, `{"error":"boundary"}`) })
		})
		s := ScopeOf(r.Verdict, svc, route)
		for _, leak := range []string{"H1", "H2", "H3", "100000", "boundary"} {
			if strings.Contains(s, leak) {
				t.Errorf("scope %q reveals %q", s, leak)
			}
		}
		if !strings.Contains(s, "holdout_suite") {
			t.Errorf("scope %q should name the failed check", s)
		}
	})
}

// ---- the replay case carries no rule claim -----------------------------------------------

func TestRun_TheReplayCaseNeedsNoRuleClaim(t *testing.T) {
	claimless := func(in *Input) {
		for i := range in.Cases {
			if in.Cases[i].Suite == SuiteReplay {
				in.Cases[i].ContractRule = ""
			}
		}
	}
	t.Run("an unlabeled replay case is judged against the rule the contract selects", func(t *testing.T) {
		r := evaluateWorld(t, createWorld(t, 422), claimless)
		wantVerdict(t, r, Proven)
		wantCase(t, r, "R0", Pass)
	})
	t.Run("and is still judged: a wrong behaviour fails", func(t *testing.T) {
		r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
			claimless(in)
			patchRuns(in, inCase("R0"), func(o *O) { respond(o, 200, payResp(1000, 1)) })
		})
		wantVerdict(t, r, Guilty)
		wantFailure(t, r, "R0", "status")
	})
	t.Run("a replay case that does name a rule must name the right one", func(t *testing.T) {
		r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
			for i := range in.Cases {
				if in.Cases[i].Suite == SuiteReplay {
					in.Cases[i].ContractRule = "valid_payment"
				}
			}
		})
		wantCase(t, r, "R0", Errored)
	})
	t.Run("every other suite still has to name its rule", func(t *testing.T) {
		for _, id := range []string{"PT1", "P1", "H1"} {
			r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
				for i := range in.Cases {
					if in.Cases[i].CaseID == id {
						in.Cases[i].ContractRule = ""
					}
				}
			})
			wantCase(t, r, id, Errored)
			wantFailure(t, r, id, "precondition")
		}
	})
}
