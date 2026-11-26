package judge

// Fail-closed rules FC-06 to FC-14 of the patch-court-trial spec, which have no row in the design
// tables (FC-01 to FC-05 are covered by the golden rows). Also the user's decisions A-1 to A-5
// (K-DEC-003, K-DEC-004) and the run-level rules of requirement R5.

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

func TestFailClosed_FC01_BaselineAndContext(t *testing.T) {
	for _, status := range []string{"MISMATCHED", "AMBIGUOUS", "NOT_ATTEMPTED"} {
		t.Run(status, func(t *testing.T) {
			r := evaluateWorld(t, createWorld(t, 422), func(in *Input) { in.Reproduction = status })
			wantVerdict(t, r, Unproven)
			wantDimension(t, r.Verdict.Dimensions.ReproductionStatus, status, "reproduction_status")
		})
	}
	t.Run("forensic fidelity is missing context", func(t *testing.T) {
		r := evaluateWorld(t, createWorld(t, 422), func(in *Input) { in.Fidelity = "FORENSIC" })
		wantVerdict(t, r, Unproven)
		wantCheck(t, r, ContextSufficient, Missing)
	})
	t.Run("approximate fidelity needs the user's approval", func(t *testing.T) {
		r := evaluateWorld(t, createWorld(t, 422), func(in *Input) { in.Fidelity = "APPROXIMATE" })
		wantVerdict(t, r, Unproven)
		wantCheck(t, r, ContextSufficient, Missing)
		r = evaluateWorld(t, createWorld(t, 422), func(in *Input) { in.Fidelity = "APPROXIMATE"; in.AllowApproximate = true })
		wantVerdict(t, r, Proven)
		wantCheck(t, r, ContextSufficient, Pass)
	})
}

func TestFailClosed_FC02_GuiltyAttachesFailingCheckAndCaseEvidence(t *testing.T) {
	r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
		patchRuns(in, inCase("P4"), func(o *O) { respond(o, 401, errBody("UNAUTHORIZED")) })
	})
	wantVerdict(t, r, Guilty)
	wantCheck(t, r, AdversarialSuite, Fail)
	c := wantCase(t, r, "P4", Fail)
	if len(c.Failures) == 0 || c.Failures[0].Detail == "" {
		t.Errorf("a failing case must carry its evidence, got %+v", c.Failures)
	}
	wantCase(t, r, "P5", Pass)
}

func TestFailClosed_FC03_MissingOrErroredObservation(t *testing.T) {
	t.Run("a missing observation gives UNPROVEN", func(t *testing.T) {
		r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
			patchRuns(in, inCase("H1"), func(o *O) { o.Host.Samples = 0 })
		})
		wantVerdict(t, r, Unproven)
		wantCheck(t, r, ObservationsTrusted, Missing)
	})
	t.Run("an incomplete scenario is missing evidence", func(t *testing.T) {
		r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
			patchRuns(in, inCase("PT1"), func(o *O) { o.Incomplete = "variable not saved" })
		})
		wantVerdict(t, r, Unproven)
		wantCase(t, r, "PT1", Missing)
	})
	t.Run("an infrastructure error sets the dimension and never proves", func(t *testing.T) {
		r := evaluateWorld(t, createWorld(t, 422), func(in *Input) { in.InfraFailed = true })
		if v := verdictOf(r); v == Proven || v == Mitigated {
			t.Errorf("verdict = %q after an infrastructure error", v)
		}
		wantCheck(t, r, InfrastructureHealthy, Errored)
		wantDimension(t, r.Verdict.Dimensions.InfrastructureStatus, "FAILED", "infrastructure_status")
	})
	t.Run("a retried job is DEGRADED but still judged", func(t *testing.T) {
		r := evaluateWorld(t, createWorld(t, 422), func(in *Input) { in.Retried = true })
		wantVerdict(t, r, Proven)
		wantDimension(t, r.Verdict.Dimensions.InfrastructureStatus, "DEGRADED", "infrastructure_status")
	})
}

func TestFailClosed_FC05_CauseNotSupportedIsMitigated(t *testing.T) {
	r := evaluateWorld(t, createWorld(t, 422), func(in *Input) { in.Hypotheses = nil })
	wantVerdict(t, r, Mitigated)
	wantDimension(t, r.Verdict.Dimensions.CausalConfidence, "NONE", "causal_confidence")
}

func TestFailClosed_FC06_BudgetOrDeadlineIsNeverAVerdict(t *testing.T) {
	for _, reason := range []string{"BUDGET", "DEADLINE"} {
		t.Run(reason+" with a failing case", func(t *testing.T) {
			r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
				in.StopReason = reason
				patchRuns(in, inCase("R0"), func(o *O) { respond(o, 401, errBody("UNAUTHORIZED")) })
			})
			wantVerdict(t, r, NotEvaluated)
		})
		t.Run(reason+" with everything passing", func(t *testing.T) {
			r := evaluateWorld(t, createWorld(t, 422), func(in *Input) { in.StopReason = reason })
			wantVerdict(t, r, NotEvaluated)
		})
	}
}

func TestFailClosed_FC07_HumanDecisionNeverChangesAVerdict(t *testing.T) {
	base := evaluateWorld(t, createWorld(t, 422), nil)
	wantVerdict(t, base, Proven)
	for _, d := range []string{"PENDING", "ACCEPTED", "REJECTED"} {
		r := evaluateWorld(t, createWorld(t, 422), func(in *Input) { in.HumanDecision = d })
		wantVerdict(t, r, Proven)
		wantDimension(t, r.Verdict.Dimensions.HumanDecision, d, "human_decision")
		if !checksEqual(base, r) {
			t.Errorf("human decision %s changed a check", d)
		}
	}
	// A rejected patch stays GUILTY when a human accepts the risk.
	r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
		in.HumanDecision = "ACCEPTED"
		patchRuns(in, inCase("PT1"), func(o *O) { respond(o, 403, errBody("FORBIDDEN")) })
	})
	wantVerdict(t, r, Guilty)
	wantCheck(t, r, ProtectedSuite, Fail)
}

func checksEqual(a, b Result) bool {
	if len(a.Checks) != len(b.Checks) {
		return false
	}
	for k, v := range a.Checks {
		if w, ok := b.Checks[k]; !ok || w.State != v.State {
			return false
		}
	}
	return true
}

func TestFailClosed_FC08_CheckStates(t *testing.T) {
	tests := []struct {
		in   CheckState
		want CheckState
	}{
		{Pass, Pass}, {Fail, Fail}, {Missing, Missing}, {Errored, Errored},
		{"", Missing},                                                             // the zero value is MISSING
		{"pass", Errored}, {"OK", Errored}, {"TRUE", Errored}, {" PASS", Errored}, // unknown is ERROR
	}
	for _, tc := range tests {
		if got := tc.in.Effective(); got != tc.want {
			t.Errorf("CheckState(%q).Effective() = %q, want %q", tc.in, got, tc.want)
		}
	}
	// Only the exact string PASS passes.
	var zero Check
	if zero.State.Effective() == Pass {
		t.Error("the zero Check must not pass")
	}
}

func TestFailClosed_FC09_CanProveNeedsEveryRequiredCheckPresentAndPass(t *testing.T) {
	required := PolicyFor(true, "p", "1").RequiredChecks
	if len(required) == 0 {
		t.Fatal("the full policy has no required checks")
	}
	all := map[CheckName]Check{}
	for _, name := range required {
		all[name] = Check{State: Pass}
	}
	if !CanProve(all, required) {
		t.Error("CanProve = false with every required check PASS")
	}
	for _, name := range required {
		for _, state := range []CheckState{Fail, Missing, Errored, "", "pass"} {
			c := cloneChecks(all)
			c[name] = Check{State: state}
			if CanProve(c, required) {
				t.Errorf("CanProve = true with %s = %q", name, state)
			}
		}
		c := cloneChecks(all)
		delete(c, name)
		if CanProve(c, required) {
			t.Errorf("CanProve = true with %s absent", name)
		}
	}
	if CanProve(nil, required) {
		t.Error("CanProve = true with no checks at all")
	}
}

func cloneChecks(m map[CheckName]Check) map[CheckName]Check {
	out := make(map[CheckName]Check, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func TestFailClosed_FC10_WeakerPolicyIsDisclosed(t *testing.T) {
	if p := PolicyFor(true, "p", "1"); p.Name != "full" || !slices.Contains(p.RequiredChecks, HoldoutSuite) {
		t.Errorf("PolicyFor(true) = %+v, want the full policy with holdout_suite", p)
	}
	if p := PolicyFor(false, "p", "1"); p.Name != "visible-only" || slices.Contains(p.RequiredChecks, HoldoutSuite) {
		t.Errorf("PolicyFor(false) = %+v, want visible-only without holdout_suite", p)
	}
	t.Run("no holdouts: PROVEN under visible-only, and the verdict says so", func(t *testing.T) {
		r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
			in.Policy = PolicyFor(false, "pol_2", "1")
			in.Pins.Holdout = false
			in.Cases = slices.DeleteFunc(in.Cases, func(c Case) bool { return c.Suite == SuiteHoldout })
			in.Runs = slices.DeleteFunc(in.Runs, func(r Run) bool { return r.Suite == SuiteHoldout })
		})
		wantVerdict(t, r, Proven)
		if r.Verdict.Policy.Name != "visible-only" {
			t.Errorf("verdict policy = %q, want visible-only", r.Verdict.Policy.Name)
		}
	})
	t.Run("holdouts exist but did not run: the full policy is UNPROVEN", func(t *testing.T) {
		r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
			in.Runs = slices.DeleteFunc(in.Runs, func(r Run) bool { return r.Suite == SuiteHoldout })
		})
		wantVerdict(t, r, Unproven)
		wantCheck(t, r, HoldoutSuite, Missing)
	})
}

func TestFailClosed_FC11_VerdictDocumentValidatesAgainstTheSchema(t *testing.T) {
	schema, err := os.ReadFile(filepath.Join("..", "..", "..", "contracts", "verdict.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	dv, err := NewDocumentValidator(schema)
	if err != nil {
		t.Fatalf("NewDocumentValidator: %v", err)
	}
	cases := map[string]func(*Input){
		"proven":    nil,
		"guilty":    func(in *Input) { patchRuns(in, inCase("PT1"), func(o *O) { respond(o, 403, errBody("FORBIDDEN")) }) },
		"unproven":  func(in *Input) { in.Reproduction = "AMBIGUOUS" },
		"mitigated": func(in *Input) { in.Hypotheses = nil },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			r := evaluateWorld(t, createWorld(t, 422), mutate)
			b, err := dv.Marshal(r.Verdict)
			if err != nil {
				t.Fatalf("Marshal: %v", err)
			}
			validateAgainstSchema(t, schema, b)
			var doc struct {
				Dimensions map[string]string `json:"dimensions"`
			}
			if err := json.Unmarshal(b, &doc); err != nil {
				t.Fatal(err)
			}
			for _, d := range []string{"investigation_status", "reproduction_status", "replay_fidelity", "candidate_verdict", "causal_confidence", "infrastructure_status", "human_decision"} {
				if doc.Dimensions[d] == "" {
					t.Errorf("dimension %s is not set", d)
				}
			}
		})
	}
	t.Run("an invalid document is refused", func(t *testing.T) {
		if _, err := dv.Marshal(Verdict{}); err == nil {
			t.Error("Marshal accepted an empty verdict document")
		}
	})
}

func validateAgainstSchema(t *testing.T, schema, doc []byte) {
	t.Helper()
	sdoc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schema))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	c.AssertFormat()
	if err := c.AddResource("verdict.schema.json", sdoc); err != nil {
		t.Fatal(err)
	}
	sch, err := c.Compile("verdict.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(doc))
	if err != nil {
		t.Fatal(err)
	}
	if err := sch.Validate(inst); err != nil {
		t.Errorf("verdict document violates the schema: %v\n%s", err, doc)
	}
}

func TestFailClosed_FC12_NoTrustedContractMeansNoPass(t *testing.T) {
	t.Run("no contract", func(t *testing.T) {
		r := evaluateWorld(t, createWorld(t, 422), func(in *Input) { in.Contract = nil })
		wantVerdict(t, r, Unproven)
		wantCheck(t, r, BusinessContract, Missing)
	})
	t.Run("a contract whose digest differs from the manifest cannot vouch, even if runs exist", func(t *testing.T) {
		r := evaluateWorld(t, createWorld(t, 422), func(in *Input) { in.Pins.Contract = false })
		wantVerdict(t, r, Unproven)
		wantCheck(t, r, BusinessContract, Errored) // R5.10 and J19: a pin mismatch is ERROR
	})
}

func TestFailClosed_FC13_RequiredCheckSet(t *testing.T) {
	want := []CheckName{BaselineMatched, ContextSufficient, PatchPolicy, BusinessContract, ProtectedSuite,
		AdversarialSufficient, AdversarialSuite, HoldoutSuite, ObservationsTrusted, InfrastructureHealthy, DeterministicRepeats}
	got := slices.Clone(PolicyFor(true, "p", "1").RequiredChecks)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("full policy requires %v, want %v", got, want)
	}
	if slices.Contains(PolicyFor(false, "p", "1").RequiredChecks, CauseExperimentallySupported) {
		t.Error("cause_experimentally_supported must not be required by any policy")
	}
	t.Run("a caller cannot shrink the required checks", func(t *testing.T) {
		r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
			in.Policy.RequiredChecks = []CheckName{BaselineMatched}
			patchRuns(in, inCase("PT1"), func(o *O) { last(o).Mocks = nil })
		})
		wantVerdict(t, r, Unproven)
	})
}

func TestFailClosed_FC14_Precedence(t *testing.T) {
	t.Run("a baseline problem outranks a failing check", func(t *testing.T) {
		r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
			in.Reproduction = "MISMATCHED"
			patchRuns(in, inCase("PT1"), func(o *O) { respond(o, 403, errBody("FORBIDDEN")) })
		})
		wantVerdict(t, r, Unproven)
	})
	t.Run("a definite failure outranks missing evidence (A-1)", func(t *testing.T) {
		r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
			patchRuns(in, inCase("PT1"), func(o *O) { respond(o, 403, errBody("FORBIDDEN")) })
			patchRuns(in, inCase("H1"), func(o *O) { last(o).Mocks = nil })
		})
		wantVerdict(t, r, Guilty)
		wantCheck(t, r, ProtectedSuite, Fail)
		wantCheck(t, r, ObservationsTrusted, Missing)
	})
	t.Run("a rejected patch with no runs is GUILTY, not UNPROVEN", func(t *testing.T) {
		r := evaluateWorld(t, createWorld(t, 422), func(in *Input) { rejectedBeforeSandbox(in, "go.sum", "build file") })
		wantVerdict(t, r, Guilty)
	})
	t.Run("missing evidence alone is UNPROVEN", func(t *testing.T) {
		r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
			patchRuns(in, inCase("P1"), func(o *O) { last(o).DB = nil })
		})
		wantVerdict(t, r, Unproven)
	})
}

// ---- assumptions A-2, A-3, A-5 ------------------------------------------------------------

func TestA2_AdequacyBoundaries(t *testing.T) {
	tests := []struct {
		name string
		a    Adequacy
		want CheckState
	}{
		{"3 valid, 3 invalid, all varied", Adequacy{Accepted: 6, Valid: 3, Invalid: 3, Varied: 6}, Pass},
		{"4 and 4 is the 8-case budget", Adequacy{Accepted: 8, Valid: 4, Invalid: 4, Varied: 4}, Pass},
		{"2 valid is too few on one branch", Adequacy{Accepted: 6, Valid: 2, Invalid: 4, Varied: 6}, Missing},
		{"2 invalid is too few on one branch", Adequacy{Accepted: 6, Valid: 4, Invalid: 2, Varied: 6}, Missing},
		{"5 in total is too few", Adequacy{Accepted: 5, Valid: 3, Invalid: 2, Varied: 5}, Missing},
		{"9 in total is over the budget", Adequacy{Accepted: 9, Valid: 4, Invalid: 5, Varied: 9}, Missing},
		{"fewer than half varied", Adequacy{Accepted: 6, Valid: 3, Invalid: 3, Varied: 2}, Missing},
		{"exactly half varied", Adequacy{Accepted: 6, Valid: 3, Invalid: 3, Varied: 3}, Pass},
		{"none accepted", Adequacy{Rejected: 6}, Missing},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := evaluateWorld(t, createWorld(t, 422), func(in *Input) { in.Adequacy = tc.a })
			wantCheck(t, r, AdversarialSufficient, tc.want)
			if tc.want == Missing {
				wantVerdict(t, r, Unproven)
			}
		})
	}
}

func TestA3_RepeatsThatDisagreeAreUnprovenNeverProvenNeverGuilty(t *testing.T) {
	t.Run("pass, fail, pass", func(t *testing.T) {
		r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
			patchRuns(in, onlyRepeat(inCase("P3"), 2), func(o *O) { respond(o, 500, `{"error":"flaky"}`) })
		})
		wantVerdict(t, r, Unproven)
		wantCheck(t, r, DeterministicRepeats, Errored)
		wantCheck(t, r, AdversarialSuite, Errored) // not FAIL: the case never gave one state
		if !slices.Contains(r.NondeterministicCases, "P3") {
			t.Errorf("nondeterministic cases = %v, want P3 (never dropped)", r.NondeterministicCases)
		}
		c := wantCase(t, r, "P3", Errored)
		if !c.Nondeterministic {
			t.Error("case P3 is not marked nondeterministic")
		}
		if !slices.Contains(r.Verdict.Counts.NondeterministicCases, "P3") {
			t.Errorf("the verdict document does not report P3: %v", r.Verdict.Counts.NondeterministicCases)
		}
	})
	t.Run("a disagreement does not hide a definite failure elsewhere (A-1)", func(t *testing.T) {
		r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
			patchRuns(in, onlyRepeat(inCase("P3"), 2), func(o *O) { respond(o, 500, `{"error":"flaky"}`) })
			patchRuns(in, inCase("PT1"), func(o *O) { respond(o, 403, errBody("FORBIDDEN")) })
		})
		wantVerdict(t, r, Guilty)
	})
}

func TestA5_CandidateThatDoesNotCompileIsGuilty(t *testing.T) {
	r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
		in.Patch.BuildError = "payment/service.go:41:2: undefined: installmentz"
		in.Runs = nil // no sandbox starts (R2.11)
	})
	wantVerdict(t, r, Guilty)
	wantCheck(t, r, BusinessContract, Fail)
}

// ---- run-level rules of R5 ----------------------------------------------------------------

func TestRun_CaseExpectationsAddToTheContractAndNeverRelaxIt(t *testing.T) {
	t.Run("an extra required field the response lacks fails", func(t *testing.T) {
		r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
			for i := range in.Cases {
				if in.Cases[i].CaseID == "P1" {
					in.Cases[i].Expect.RequiredFields = []string{"receipt_url"}
				}
			}
		})
		wantVerdict(t, r, Guilty)
		wantFailure(t, r, "P1", "required_field")
	})
	t.Run("a case that allows a status the contract forbids does not relax it", func(t *testing.T) {
		r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
			for i := range in.Cases {
				if in.Cases[i].CaseID == "R0" {
					in.Cases[i].Expect.AllowedStatus = []int{200}
				}
			}
			patchRuns(in, inCase("R0"), func(o *O) { respond(o, 200, payResp(1000, 1)) })
		})
		wantVerdict(t, r, Guilty)
		wantFailure(t, r, "R0", "status")
	})
}

func TestRun_StatusMustBeInTheAllowedSetNotJustTheClass(t *testing.T) {
	r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
		patchRuns(in, inCase("P4"), func(o *O) { respond(o, 409, errBody("INVALID_INSTALLMENTS")) }) // 4xx, wrong status
	})
	wantVerdict(t, r, Guilty)
	wantFailure(t, r, "P4", "status")
}

func TestRun_ErrorCodeMustMatchExactly(t *testing.T) {
	r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
		patchRuns(in, inCase("P4"), func(o *O) { respond(o, 422, errBody("BAD_REQUEST")) })
	})
	wantVerdict(t, r, Guilty)
	wantFailure(t, r, "P4", "error_code")
}

func TestRun_RequiredResponseFieldMissing(t *testing.T) {
	r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
		patchRuns(in, inCase("PT1"), func(o *O) { respond(o, 201, `{"payment_id":"pay_new","status":"CAPTURED"}`) })
	})
	wantVerdict(t, r, Guilty)
	wantFailure(t, r, "PT1", "required_field")
}

func TestRun_NamedInvariantsHoldOnEveryCase(t *testing.T) {
	t.Run("ledger_balanced", func(t *testing.T) {
		r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
			patchRuns(in, inCase("PT1"), func(o *O) {
				mutateDB(o, func(s *inspectorSnapshot) { setCol(s, "ledger_entries", "ln2", "amount", n(4999)) })
			})
		})
		wantVerdict(t, r, Guilty)
		wantFailure(t, r, "PT1", "invariant")
	})
	t.Run("installment_plan_sums_to_amount", func(t *testing.T) {
		r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
			patchRuns(in, inCase("PT1"), func(o *O) {
				mutateDB(o, func(s *inspectorSnapshot) { setCol(s, "payments", "pay_new", "first_installment_amount", n(1667)) })
			})
		})
		wantVerdict(t, r, Guilty)
		wantFailure(t, r, "PT1", "invariant")
	})
	t.Run("no_negative_balance", func(t *testing.T) {
		r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
			patchRuns(in, inCase("PT1"), func(o *O) {
				mutateDB(o, func(s *inspectorSnapshot) { setCol(s, "accounts", "acc_b", "balance", n(-5)) })
			})
		})
		wantVerdict(t, r, Guilty)
		wantFailure(t, r, "PT1", "invariant")
	})
	t.Run("refunds_not_exceeding_payment on a branch that should have refused", func(t *testing.T) {
		r := evaluateWorld(t, refundWorld(t, 422), func(in *Input) {
			patchRuns(in, inCase("P5"), func(o *O) {
				respond(o, 201, refundResp("pay_1", 6000))
				mutateDB(o, applyRefund("cus_a", "pay_1", 6000))
			})
		})
		wantVerdict(t, r, Guilty)
		wantFailure(t, r, "P5", "invariant")
	})
}

func TestRun_AppReportedDataMayAddAFailureAndNeverRemoveOne(t *testing.T) {
	r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
		patchRuns(in, inCase("P1"), func(o *O) {
			last(o).Observation.AppEvents = []json.RawMessage{json.RawMessage(sdkEvent("http_request_failed", "HTTP_500_RECOVERED"))}
		})
	})
	wantVerdict(t, r, Guilty)
	wantFailure(t, r, "P1", "no_panic")
}

func TestRun_NoPanicComesFromTrustedData(t *testing.T) {
	tests := map[string]func(*O){
		"transport failure": func(o *O) { last(o).Observation.Transport = "transport_failure" },
		"5xx":               func(o *O) { respond(o, 502, `{"error":"bad gateway"}`) },
		"container stopped": func(o *O) { o.AppState.Running = false },
		"oom killed":        func(o *O) { o.Host.OOMKilled = true },
	}
	for name, f := range tests {
		t.Run(name, func(t *testing.T) {
			r := evaluateWorld(t, createWorld(t, 422), func(in *Input) { patchRuns(in, inCase("P2"), f) })
			if v := verdictOf(r); v == Proven || v == Mitigated {
				t.Errorf("verdict = %q", v)
			}
			c, ok := caseResult(r, "P2")
			if !ok || c.State == Pass {
				t.Errorf("case P2 = %+v, want a non-PASS state", c)
			}
		})
	}
	t.Run("a sampled memory peak alone is never a verdict", func(t *testing.T) {
		r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
			patchRuns(in, inCase("P2"), func(o *O) { o.Host.MemoryPeakBytes, o.Host.MemoryLimit = 255<<20, 256<<20 })
		})
		wantVerdict(t, r, Proven)
	})
}

func TestRun_IdenticalInputGivesIdenticalDocument(t *testing.T) {
	schema, err := os.ReadFile(filepath.Join("..", "..", "..", "contracts", "verdict.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	dv, err := NewDocumentValidator(schema)
	if err != nil {
		t.Fatalf("NewDocumentValidator: %v", err)
	}
	a, err := dv.Marshal(evaluateWorld(t, createWorld(t, 422), nil).Verdict)
	if err != nil {
		t.Fatal(err)
	}
	b, err := dv.Marshal(evaluateWorld(t, createWorld(t, 422), nil).Verdict)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) || !strings.Contains(string(a), `"verdict":"PROVEN"`) {
		t.Errorf("documents differ or are not PROVEN:\n%s\n%s", a, b)
	}
}
