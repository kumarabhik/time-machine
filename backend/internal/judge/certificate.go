package judge

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Certificate is verdict.schema.json#/$defs/Certificate: the patch certificate the report and the
// PDF show (design §33.17). It is built from the verdict document alone.
type Certificate struct {
	InvestigationID      string                   `json:"investigation_id"`
	Verdict              VerdictValue             `json:"verdict"`
	PolicyName           string                   `json:"policy_name"`
	Scope                string                   `json:"scope"`
	BaselineMatch        string                   `json:"baseline_match"`
	Fidelity             string                   `json:"fidelity"`
	CausalConfidence     string                   `json:"causal_confidence"`
	ContractChecks       map[CheckName]CheckState `json:"contract_checks"`
	Counts               Counts                   `json:"counts"`
	ForbiddenEdits       []string                 `json:"forbidden_edits"`
	InfrastructureErrors []string                 `json:"infrastructure_errors"`
	ProductionDeployment string                   `json:"production_deployment"`
	Hashes               map[string]*string       `json:"hashes"`
	HumanDecision        string                   `json:"human_decision"`
	RepeatPolicy         *RepeatPolicy            `json:"repeat_policy,omitempty"`
	IssuedAt             time.Time                `json:"issued_at"`
}

// ScopeOf is the one-sentence statement of what a verdict covers. A verdict that is not PROVEN or
// MITIGATED claims no scope: it names the required checks that did not pass. It names counts
// only, never a case (a holdout stays sealed).
func ScopeOf(v Verdict, service, route string) string {
	where := fmt.Sprintf("service %s, route %s, policy %s v%s", service, route, v.Policy.Name, strings.TrimPrefix(v.Policy.Version, "v"))
	if v.Verdict != Proven && v.Verdict != Mitigated {
		var open []string
		for _, name := range v.Policy.RequiredChecks {
			if s := v.Checks[name].State.Effective(); s != Pass {
				open = append(open, fmt.Sprintf("%s (%s)", name, s))
			}
		}
		slices.Sort(open)
		return fmt.Sprintf("%s: required checks that did not pass: %s; %s.", v.Verdict, strings.Join(open, ", "), where)
	}
	holdouts := fmt.Sprintf("%d holdout", v.Counts.Holdouts.Total)
	if v.Policy.Name == "visible-only" {
		holdouts = "no sealed holdouts (visible-only policy, a disclosed weaker check)"
	}
	cause := "the cause is experimentally supported"
	if v.Verdict == Mitigated {
		cause = "the cause is not experimentally confirmed (the failure is prevented, the cause is unconfirmed)"
	}
	return fmt.Sprintf("%s within stated scope: %s; %d protected, %d adversarial and %s cases, each run %d times on a fresh database; %s; the patch was not deployed to production.",
		v.Verdict, where, v.Counts.Protected.Total, v.Counts.AdversarialAccepted.Total, holdouts, RepeatsPerCase, cause)
}

// CertificateOf builds the certificate of a verdict document. repeats is the repeat policy of the
// cases that ran, or nil when none ran (a patch rejected before the sandbox).
func CertificateOf(v Verdict, service, route string, repeats *RepeatPolicy) Certificate {
	checks := make(map[CheckName]CheckState, len(v.Checks))
	for name, c := range v.Checks {
		checks[name] = c.State.Effective()
	}
	manifest, contract, testSet := v.Hashes.ManifestHash, v.Hashes.ContractHash, v.Hashes.TestSetHash
	infra := []string{}
	if c, ok := v.Checks[InfrastructureHealthy]; ok && c.State.Effective() != Pass {
		infra = append(infra, fmt.Sprintf("%s: %s", InfrastructureHealthy, c.Detail))
	}
	return Certificate{
		InvestigationID: v.InvestigationID, Verdict: v.Verdict, PolicyName: v.Policy.Name,
		Scope:         ScopeOf(v, service, route),
		BaselineMatch: v.Dimensions.ReproductionStatus, Fidelity: v.Dimensions.ReplayFidelity, CausalConfidence: v.Dimensions.CausalConfidence,
		ContractChecks: checks, Counts: v.Counts, ForbiddenEdits: nonNil(slices.Clone(v.ForbiddenEdits)), InfrastructureErrors: infra,
		ProductionDeployment: "not performed",
		Hashes: map[string]*string{
			"manifest": &manifest, "contract": &contract, "test_set": &testSet,
			"patch": v.Hashes.PatchHash, "tree": v.Hashes.TreeHash, "image": v.Hashes.ImageDigest,
		},
		HumanDecision: v.Dimensions.HumanDecision, RepeatPolicy: repeats, IssuedAt: v.IssuedAt,
	}
}
