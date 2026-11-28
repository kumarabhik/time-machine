package trial

// L01: each stored execution names the contract rule the Judge held it to, except a holdout's,
// which stays sealed (R8.5).

import "testing"

func TestVerify_ExecutionsStoreTheirContractRuleButHoldoutsStoreNone(t *testing.T) {
	fx := newFixture(t)
	fx.toVerify()
	fx.mustStage(StageVerify)
	if got := fx.scalar(`SELECT count(*) FROM test_executions WHERE suite <> 'holdout' AND (contract_rule IS NULL OR contract_rule = '')`); got != "0" {
		t.Errorf("%s visible executions without a rule", got)
	}
	if got := fx.scalar(`SELECT count(*) FROM test_executions WHERE suite = 'holdout' AND contract_rule IS NOT NULL`); got != "0" {
		t.Errorf("%s holdout executions name a rule", got)
	}
	if got := fx.scalar(`SELECT count(DISTINCT contract_rule) FROM test_executions WHERE case_id = 'R0'`); got != "1" {
		t.Errorf("R0's repeats name %s rules, want 1", got)
	}
}
