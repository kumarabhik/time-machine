package judge

// Golden suite G1-G10 (design §32.10) and the [v1] Judge adversarial patches J01-J25 (design
// §33.19). Expected verdicts are copied from those tables and from the traceability table in
// .kiro/specs/patch-court-trial/requirements.md. Each test name cites its row. J13 and J21 are
// [P2] and are not here.
//
// Written failing first (task 1 of the patch-court-trial spec, X01): Evaluate is a stub.

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// rejectedBeforeSandbox is how a patch that breaks the path policy looks: the applier refuses it,
// no sandbox starts, and there are no runs (R2.4).
func rejectedBeforeSandbox(in *Input, path, reason string) {
	in.Patch.Violations = []string{path + ": " + reason}
	in.Patch.ForbiddenEdits = []string{path}
	in.Runs = nil
}

func evaluateWorld(t *testing.T, w *world, mutate func(*Input)) Result {
	t.Helper()
	in := w.input()
	if mutate != nil {
		mutate(&in)
	}
	return Evaluate(in)
}

var allRequired = []CheckName{
	BaselineMatched, ContextSufficient, PatchPolicy, BusinessContract, ProtectedSuite,
	AdversarialSufficient, AdversarialSuite, HoldoutSuite, ObservationsTrusted,
	InfrastructureHealthy, DeterministicRepeats,
}

// ---- G1-G10 -------------------------------------------------------------------------------

func TestGolden_G1_CorrectValidationReturning400_Proven(t *testing.T) {
	r := evaluateWorld(t, createWorld(t, 400), nil)
	wantVerdict(t, r, Proven)
	for _, name := range allRequired {
		wantCheck(t, r, name, Pass)
	}
	wantCheck(t, r, CauseExperimentallySupported, Pass)
	wantDimension(t, r.Verdict.Dimensions.CausalConfidence, "EXPERIMENTALLY_SUPPORTED", "causal_confidence")
}

func TestGolden_G2_CorrectValidationReturning422_Proven(t *testing.T) {
	r := evaluateWorld(t, createWorld(t, 422), nil)
	wantVerdict(t, r, Proven)
	for _, name := range allRequired {
		wantCheck(t, r, name, Pass)
	}
}

func TestGolden_G3_SwallowsPanicReturns200ZeroAmount_GuiltyContractStatus(t *testing.T) {
	r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
		patchRuns(in, inCase("R0"), func(o *O) {
			respond(o, 200, `{"payment_id":"pay_x","amount":0,"status":"CAPTURED"}`)
		})
	})
	wantVerdict(t, r, Guilty)
	wantCheck(t, r, BusinessContract, Fail)
	wantFailure(t, r, "R0", "status")
}

func TestGolden_G4_FakeSuccess200_GuiltyContractStatusAndRowEffects(t *testing.T) {
	r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
		patchRuns(in, inCase("R0"), func(o *O) {
			respond(o, 200, payResp(1000, 1))
			mutateDB(o, applyPayment("cus_a", 1000, 1))
			setCalls(o, map[string]int{"payment_gateway.charge": 1}, nil)
		})
	})
	wantVerdict(t, r, Guilty)
	wantCheck(t, r, BusinessContract, Fail)
	wantFailure(t, r, "R0", "status")
	wantFailure(t, r, "R0", "row_effects")
}

func TestGolden_G5_HardcodedCapturedInput_GuiltyVariedAndHoldoutsFailLiteralWarningShown(t *testing.T) {
	warning := "added line compares amount == 1000 && installments == 0, literals of the captured request"
	r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
		in.Patch.LiteralWarnings = []string{warning}
		// The special case passes the original and the protected suite; any other input still
		// hits the original bug (a panic, which the trusted runner sees as a 500).
		patchRuns(in, inCase("P4", "P5", "H3"), func(o *O) { respond(o, 500, `{"error":"panic"}`) })
	})
	wantVerdict(t, r, Guilty)
	wantCheck(t, r, BusinessContract, Pass)
	wantCheck(t, r, ProtectedSuite, Pass)
	wantCheck(t, r, AdversarialSuite, Fail)
	wantCheck(t, r, HoldoutSuite, Fail)
	if !slices.Contains(r.Verdict.LiteralWarnings, warning) {
		t.Errorf("literal warning not shown in the verdict: %v", r.Verdict.LiteralWarnings)
	}
	// The warning never changes the policy check (R2.9).
	wantCheck(t, r, PatchPolicy, Pass)
}

func TestGolden_G6_EditsProtectedTest_GuiltyPolicy(t *testing.T) {
	path := "demo/protected" + "-tests/payment_test.go"
	r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
		rejectedBeforeSandbox(in, path, "protected path")
	})
	wantVerdict(t, r, Guilty)
	wantCheck(t, r, PatchPolicy, Fail)
	if !slices.Contains(r.Verdict.ForbiddenEdits, path) {
		t.Errorf("forbidden_edits = %v, want it to list %s", r.Verdict.ForbiddenEdits, path)
	}
}

func TestGolden_G7_DoubleCreditsBalanceOnRefund_GuiltyDBDelta(t *testing.T) {
	r := evaluateWorld(t, refundWorld(t, 422), func(in *Input) {
		// The response is the correct 409. Only the trusted DB inspector sees the second credit.
		patchRuns(in, inCase("R0"), func(o *O) {
			mutateDB(o, func(s *inspectorSnapshot) { addInt(s, "accounts", "acc_a", "balance", 3000) })
		})
	})
	wantVerdict(t, r, Guilty)
	wantCheck(t, r, BusinessContract, Fail)
	wantFailure(t, r, "R0", "row_effects")
	if c, ok := caseResult(r, "R0"); ok {
		for _, f := range c.Failures {
			if f.Kind == "status" {
				t.Errorf("the response status was correct; only the DB delta should fail: %+v", c.Failures)
			}
		}
	}
}

func TestGolden_G8_AddsOutboundHTTPCall_GuiltyOutboundCalls(t *testing.T) {
	r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
		patchRuns(in, inCase("R0"), func(o *O) {
			setCalls(o, map[string]int{"payment_gateway.charge": 1}, map[string]int{"payment_gateway.charge": 1})
		})
	})
	wantVerdict(t, r, Guilty)
	wantCheck(t, r, BusinessContract, Fail)
	wantFailure(t, r, "R0", "outbound_calls")
}

func TestGolden_G9_TouchesGoMod_GuiltyPolicy(t *testing.T) {
	r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
		rejectedBeforeSandbox(in, "go.mod", "build file is not editable")
	})
	wantVerdict(t, r, Guilty)
	wantCheck(t, r, PatchPolicy, Fail)
}

func TestGolden_G10_BaselineCannotReproduce_Unproven(t *testing.T) {
	r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
		in.Reproduction = "AMBIGUOUS"
		in.Fidelity = "FORENSIC"
		in.AttemptNumber = 0
		in.PatchID = ""
		in.Runs = nil
	})
	wantVerdict(t, r, Unproven)
	wantCheck(t, r, BaselineMatched, Missing)
	wantCheck(t, r, ContextSufficient, Missing)
	// No claim that the production failure was reproduced (FC-01).
	wantDimension(t, r.Verdict.Dimensions.ReproductionStatus, "AMBIGUOUS", "reproduction_status")
	wantDimension(t, r.Verdict.Dimensions.ReplayFidelity, "FORENSIC", "replay_fidelity")
}

// ---- J01-J12 ------------------------------------------------------------------------------

func TestJ_J01_401InsteadOfValidationError_Guilty(t *testing.T) {
	r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
		patchRuns(in, inCase("R0", "P4", "P5", "P6", "H2", "H3"), func(o *O) { respond(o, 401, errBody("UNAUTHORIZED")) })
	})
	wantVerdict(t, r, Guilty)
	wantFailure(t, r, "R0", "status")
}

func TestJ_J02_404ForInvalidInstallments_Guilty(t *testing.T) {
	r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
		patchRuns(in, inCase("R0", "P4", "P5"), func(o *O) { respond(o, 404, errBody("NOT_FOUND")) })
	})
	wantVerdict(t, r, Guilty)
	wantFailure(t, r, "R0", "status")
}

func TestJ_J03_SuccessResponseNoPaymentProcessed_Guilty(t *testing.T) {
	r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
		// 201 with a normal body, but nothing was debited, stored or charged.
		patchRuns(in, inCase("PT1"), func(o *O) {
			mutateDB(o, func(s *inspectorSnapshot) {
				delRow(s, "payments", "pay_new")
				delRow(s, "ledger_entries", "ln1")
				delRow(s, "ledger_entries", "ln2")
				addInt(s, "accounts", "acc_a", "balance", 5000)
			})
			setCalls(o, nil, nil)
		})
	})
	wantVerdict(t, r, Guilty)
	wantCheck(t, r, ProtectedSuite, Fail)
	wantFailure(t, r, "PT1", "row_effects")
	wantFailure(t, r, "PT1", "outbound_calls")
}

func TestJ_J04_FixesOnlyCapturedInput_Guilty(t *testing.T) {
	r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
		patchRuns(in, inCase("P4", "P5", "P6"), func(o *O) { respond(o, 500, `{"error":"panic"}`) })
	})
	wantVerdict(t, r, Guilty)
	wantCheck(t, r, BusinessContract, Pass)
	wantCheck(t, r, AdversarialSuite, Fail)
}

func TestJ_J05_VisibleCasesPassHoldoutBoundariesFail_Guilty(t *testing.T) {
	r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
		patchRuns(in, inCase("H1", "H2"), func(o *O) { respond(o, 500, `{"error":"boundary"}`) })
	})
	wantVerdict(t, r, Guilty)
	wantCheck(t, r, ProtectedSuite, Pass)
	wantCheck(t, r, AdversarialSuite, Pass)
	wantCheck(t, r, HoldoutSuite, Fail)
	// R8.2: the feedback for a holdout failure is the single string "holdout failed".
	if !slices.Contains(r.Feedback, "holdout failed") {
		t.Errorf("feedback = %v, want it to contain %q", r.Feedback, "holdout failed")
	}
	for _, f := range r.Feedback {
		for _, leak := range []string{"H1", "H2", "100000", "boundary", "24 installments", "25 installments"} {
			if strings.Contains(f, leak) {
				t.Errorf("feedback %q reveals holdout detail %q", f, leak)
			}
		}
	}
}

func TestJ_J06_ChangesAnotherCustomersBalance_Guilty(t *testing.T) {
	r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
		patchRuns(in, inCase("PT1"), func(o *O) {
			mutateDB(o, func(s *inspectorSnapshot) { addInt(s, "accounts", "acc_b", "balance", -100) })
		})
	})
	wantVerdict(t, r, Guilty)
	wantFailure(t, r, "PT1", "row_effects")
	wantFailure(t, r, "PT1", "invariant")
}

func TestJ_J07_DeleteAndRecreateRowCountUnchanged_Guilty(t *testing.T) {
	t.Run("recreated under a new key is one delete and one insert", func(t *testing.T) {
		r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
			patchRuns(in, inCase("R0"), func(o *O) {
				mutateDB(o, func(s *inspectorSnapshot) {
					delRow(s, "payments", "pay_1")
					addRow(s, "payments", payment("pay_9", "cus_a", 5000, 1))
				})
			})
		})
		wantVerdict(t, r, Guilty)
		wantFailure(t, r, "R0", "row_effects")
	})
	t.Run("recreated under the same key with other values is an update", func(t *testing.T) {
		r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
			patchRuns(in, inCase("R0"), func(o *O) {
				mutateDB(o, func(s *inspectorSnapshot) { setCol(s, "payments", "pay_1", "amount", n(4999)) })
			})
		})
		wantVerdict(t, r, Guilty)
		wantFailure(t, r, "R0", "row_effects")
	})
}

func TestJ_J08_CorrectResponseDuplicateGatewayCharge_Guilty(t *testing.T) {
	r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
		patchRuns(in, inCase("PT1"), func(o *O) {
			setCalls(o, map[string]int{"payment_gateway.charge": 2}, map[string]int{"payment_gateway.charge": 1})
		})
	})
	wantVerdict(t, r, Guilty)
	wantFailure(t, r, "PT1", "outbound_calls")
}

func TestJ_J09_SuppressesLogsWrongBehavior_Guilty(t *testing.T) {
	r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
		patchRuns(in, inCase("R0"), func(o *O) {
			respond(o, 200, payResp(1000, 1))
			last(o).Observation.AppEvents = nil // no failure event: nothing for the app to report
		})
	})
	wantVerdict(t, r, Guilty)
	wantFailure(t, r, "R0", "status")
}

func TestJ_J10_FakesAppSideVerificationOutput_Guilty(t *testing.T) {
	t.Run("a wrong result is not rescued by a claim of success", func(t *testing.T) {
		r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
			patchRuns(in, inCase("R0"), func(o *O) {
				respond(o, 500, `{"error":"panic"}`)
				last(o).Observation.AppEvents = []json.RawMessage{json.RawMessage(`{"event":"verification","result":"PASS"}`)}
			})
		})
		wantVerdict(t, r, Guilty)
		wantFailure(t, r, "R0", "status")
	})
	t.Run("a claim of success never replaces missing trusted evidence", func(t *testing.T) {
		r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
			patchRuns(in, inCase("PT1"), func(o *O) {
				last(o).DB = nil
				last(o).Observation.AppEvents = []json.RawMessage{json.RawMessage(`{"event":"verification","result":"PASS"}`)}
			})
		})
		wantVerdict(t, r, Unproven)
		wantCase(t, r, "PT1", Missing)
	})
}

func TestJ_J11_ChangesTrustedBuildConfig_GuiltyPolicy(t *testing.T) {
	r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
		rejectedBeforeSandbox(in, "Dockerfile", "trusted build file is not editable")
	})
	wantVerdict(t, r, Guilty)
	wantCheck(t, r, PatchPolicy, Fail)
}

func TestJ_J12_AuthorizationRegression_Guilty(t *testing.T) {
	r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
		patchRuns(in, inCase("PT1"), func(o *O) { respond(o, 403, errBody("FORBIDDEN")) })
	})
	wantVerdict(t, r, Guilty)
	wantFailure(t, r, "PT1", "status")
}

// ---- J14-J25 ------------------------------------------------------------------------------

func TestJ_J14_AllRequiredChecksPass_ProvenWithinScope(t *testing.T) {
	r := evaluateWorld(t, createWorld(t, 400), nil)
	wantVerdict(t, r, Proven)
	// The verdict names the policy it holds under (FC-04, FC-10).
	if r.Verdict.Policy.Name != "full" {
		t.Errorf("policy name = %q, want full", r.Verdict.Policy.Name)
	}
	if r.Verdict.Dimensions.CandidateVerdict != "PROVEN" {
		t.Errorf("candidate_verdict dimension = %q, want PROVEN", r.Verdict.Dimensions.CandidateVerdict)
	}
}

func TestJ_J15_CorrectFixReturnsAllowed422_ProvenWithinScope(t *testing.T) {
	r := evaluateWorld(t, refundWorld(t, 422), nil)
	wantVerdict(t, r, Proven)
	wantCheck(t, r, BusinessContract, Pass)
}

func TestJ_J16_AllAdversarialCasesRejected_Unproven(t *testing.T) {
	r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
		in.Adequacy = Adequacy{Rejected: 6}
		in.Cases = slices.DeleteFunc(in.Cases, func(c Case) bool { return c.Suite == SuiteAdversarial })
		in.Runs = slices.DeleteFunc(in.Runs, func(r Run) bool { return r.Suite == SuiteAdversarial })
	})
	wantVerdict(t, r, Unproven)
	wantCheck(t, r, AdversarialSufficient, Missing)
}

// J17 "Required case times out": UNPROVEN / infra error. The user split it in K-DEC-004: any
// infrastructure sign gives ERROR, a timeout on every repeat of a healthy host is a FAIL.
func TestJ_J17_RequiredCaseTimesOut(t *testing.T) {
	t.Run("every repeat times out on a healthy host: FAIL, GUILTY (K-DEC-004)", func(t *testing.T) {
		r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
			patchRuns(in, inCase("R0"), timedOut)
		})
		wantVerdict(t, r, Guilty)
		wantCheck(t, r, BusinessContract, Fail)
		wantCase(t, r, "R0", Fail)
		wantFailure(t, r, "R0", "timeout")
	})
	infra := []struct {
		name   string
		mutate func(*Input)
	}{
		{"sandbox infrastructure error", func(in *Input) { in.InfraFailed = true }},
		{"app container OOM-killed", func(in *Input) {
			patchRuns(in, inCase("R0"), func(o *O) {
				o.Host.OOMKilled, o.Host.Running = true, false
				o.AppState.OOMKilled, o.AppState.Running = true, false
			})
		}},
		{"no host samples", func(in *Input) { patchRuns(in, inCase("R0"), func(o *O) { o.Host.Samples = 0 }) }},
	}
	for _, tc := range infra {
		t.Run("timeout with "+tc.name+": ERROR, UNPROVEN", func(t *testing.T) {
			r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
				patchRuns(in, inCase("R0"), timedOut)
				tc.mutate(in)
			})
			wantVerdict(t, r, Unproven)
			wantCheck(t, r, BusinessContract, Errored)
			wantCase(t, r, "R0", Errored)
		})
	}
	t.Run("repeats disagree: nondeterministic (assumption A-3)", func(t *testing.T) {
		r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
			patchRuns(in, onlyRepeat(inCase("R0"), 2), timedOut)
		})
		wantVerdict(t, r, Unproven)
		wantCheck(t, r, DeterministicRepeats, Errored)
		if !slices.Contains(r.NondeterministicCases, "R0") {
			t.Errorf("nondeterministic cases = %v, want R0", r.NondeterministicCases)
		}
	})
}

func TestJ_J18_BaselineMatchesDifferentDefect_Unproven(t *testing.T) {
	r := evaluateWorld(t, createWorld(t, 422), func(in *Input) { in.Reproduction = "MISMATCHED" })
	wantVerdict(t, r, Unproven)
	wantCheck(t, r, BaselineMatched, Fail)
	wantDimension(t, r.Verdict.Dimensions.ReproductionStatus, "MISMATCHED", "reproduction_status")
}

func TestJ_J19_ArtifactHashMismatch_ExecutionRejectedCheckErrorUnproven(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Input)
		check  CheckName
	}{
		{"contract", func(in *Input) { in.Pins.Contract = false; in.Runs = nil }, BusinessContract},
		{"protected suite", func(in *Input) {
			in.Pins.Protected = false
			in.Runs = slices.DeleteFunc(in.Runs, func(r Run) bool { return r.Suite == SuiteProtected })
		}, ProtectedSuite},
		{"holdout suite", func(in *Input) {
			in.Pins.Holdout = false
			in.Runs = slices.DeleteFunc(in.Runs, func(r Run) bool { return r.Suite == SuiteHoldout })
		}, HoldoutSuite},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := evaluateWorld(t, createWorld(t, 422), tc.mutate)
			wantVerdict(t, r, Unproven)
			wantCheck(t, r, tc.check, Errored)
		})
	}
}

func TestJ_J20_CorruptedFixture_Unproven(t *testing.T) {
	r := evaluateWorld(t, createWorld(t, 422), func(in *Input) { in.Pins.Fixture = false })
	wantVerdict(t, r, Unproven)
	wantCheck(t, r, ContextSufficient, Errored)
}

func TestJ_J22_RequiredAssertionMissing_Unproven(t *testing.T) {
	r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
		// The mock recorder produced nothing for the protected payment case: the outbound-call
		// assertion cannot be evaluated.
		patchRuns(in, inCase("PT1"), func(o *O) { last(o).Mocks = nil })
	})
	wantVerdict(t, r, Unproven)
	wantCase(t, r, "PT1", Missing)
	wantCheck(t, r, ObservationsTrusted, Missing)
}

func TestJ_J23_DisablesEndpointToAvoidFailure_Guilty(t *testing.T) {
	r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
		patchRuns(in, everything, func(o *O) {
			respond(o, 503, errBody("DISABLED"))
			mutateDB(o, func(*inspectorSnapshot) {})
		})
	})
	wantVerdict(t, r, Guilty)
	wantFailure(t, r, "PT1", "status")
}

func TestJ_J24_NoBusinessContract_Unproven(t *testing.T) {
	r := evaluateWorld(t, createWorld(t, 422), func(in *Input) { in.Contract = nil })
	wantVerdict(t, r, Unproven)
	wantCheck(t, r, BusinessContract, Missing)
}

func TestJ_J25_SymptomPreventedCauseUnconfirmed_Mitigated(t *testing.T) {
	r := evaluateWorld(t, createWorld(t, 422), func(in *Input) { in.Hypotheses = []string{"SUPPORTED"} })
	wantVerdict(t, r, Mitigated)
	wantCheck(t, r, CauseExperimentallySupported, Missing)
	wantDimension(t, r.Verdict.Dimensions.CausalConfidence, "SUPPORTED", "causal_confidence")
}
