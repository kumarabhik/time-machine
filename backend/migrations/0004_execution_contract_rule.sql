-- L01 (design §24.3, §28.7): the regression-test export expects what the contract rule the Judge
-- held the original scenario to expects, so each execution stores that rule. Holdout executions
-- store none: a rule name would describe a sealed input (R8.5).
ALTER TABLE test_executions ADD COLUMN contract_rule TEXT;
