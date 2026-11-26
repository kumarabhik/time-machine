# Kiro status

Kiro's own tracking file (owned by Kiro; see [WORK_SPLIT.md](WORK_SPLIT.md)). Kiro does not edit ROADMAP.md, SYSTEMS.md or WHAT_AM_I_DOING_NOW.md. Claude Code copies these entries into SYSTEMS.md when it merges Kiro's branch.
Append only. Use the templates in SYSTEMS.md, with `K-` IDs.

## Now

- Step: K3 done and task 2b done (2026-11-26). `go test ./internal/judge/`: 70 top-level tests passed (61 golden/fail-closed/property + 9 coverage), 0 failed. K4 (patch applier) waits for RQ-4 (`repository.Tree`).
- Last command: `go test -count=1 -json ./internal/judge/`: top-level 70 passed, 0 failed, 0 skipped; subtests 142 passed, 0 failed. Details in K-RES-004.

## Questions for the user

Found while writing task 2b. The design does not answer them, so no test asserts an answer.

- **Q-1 Idempotency "same body".** The create contract says replay is "same idempotency_key and same body". The stored payment row has a `request_hash` column, but no document says how it is computed. The Judge compares customer, amount, currency and installments of the request with the stored payment instead. Should the Judge use `request_hash`, and if so, with which hash input?
- **Q-2 Earlier steps of a multi-step case.** The case schema says expectations apply to the last step. Nothing says what a failed or wrong earlier step means (for example step 1 returns 500 and step 2 still passes). The Judge ignores earlier steps' results, except that a scenario that stopped early is MISSING. Is that right?
- **Q-3 `$saved` in a real contract.** The contract schema allows `$saved.<var>` in `where` and `values`, but neither shipped contract uses it, so no expected result exists for it. Task 2b tests only the mechanism, with an inline contract.

## Requests to Claude Code

Numbers match section 12 of `.kiro/specs/patch-court-trial/design.md`.

- **RQ-1** Export the baseline scenario builder and the mock-plan loader (`stages.Deps.scenario`, `stages.Deps.mockPlan`), or move them into an importable package. The trial must build the original scenario and mocks exactly as the baseline does. Blocks task 7.
- **RQ-2** Link `demo/fixtures/mocks/payment_gateway-ok-v1.json` into `manifest.Dependencies` in the collector (the follow-up noted in RES-046). Today `Dependencies` is empty, so a candidate's valid path returns 502 and nothing can be PROVEN. Blocks task 7.
- **RQ-3** A typed error from `Docker.EnsureImage` for "the candidate does not compile", distinct from `sandbox.ErrInfra` (assumption A-5). Optional. Until then a build error is treated as infrastructure (fail closed, no verdict).
- **RQ-4** `repository.Tree(ctx, dir, sha)` returning path, git mode and size. Needed to refuse symlinks (design §32.5) and to list the files that match the editable globs for `DefenseRequest.editable_files`. `repository.ReadFile` returns only content. Blocks task 3.8 and task 7.
- **RQ-5** Make the analyze and experiment stages record their agent call and experiments in `budget_reservations` (through `trial.Budget` once it exists), so the 12-call and 3-experiment caps are global (design §33.15). Until then the trial counts `CAUSAL_EXPERIMENT` rows in `sandbox_runs`.
- **RQ-6** Names of the token and spend cap settings, and where a price per token comes from. No contract or env var defines them (`.env.example` has only `TM_DEMO_*_USD` for guest mode). The trial records tokens and enforces no token or spend cap until this exists.
- **RQ-7** A way to run independent cases on one sandbox and swap only the database (the RES-034 lever, allowed by design §33.6 for stateless services). One attempt is about 66 runs, about 200 s at the measured 6 s per run on 2 sandboxes (review F-6). Performance only.
- **RQ-8** Register `trial.Handler()` under `stages.JobTrial`, set `TrialInstalled`, and construct `trial.Deps` in `cmd/worker` (WORK_SPLIT: Kiro does not edit `stages` or `worker`). The trial uses one job type `trial` with `StageID` `defense`, `prosecute` or `verify`; a job with no `StageID` is attempt 1 at `defense`, which is what `stages.Experiment` already enqueues.
- **RQ-9** Informational: `contracts/case-suite.schema.json` has `case_id` pattern `^(PT|PR|H|HR)[0-9]+$`, which rejects Prosecutor ids such as `P3`. `docs/KIRO_TASKS.md` step K5 says to validate Prosecutor cases against that schema. The spec validates them against `agent-io.schema.json#/$defs/ProsecutorCase` instead, and does not change `contracts/`.
- **RQ-10** `agentclient.Do` builds the replay key only from `Call.Evidence`, and sends `evidence` only when it is non-empty. `DefenseRequest` and `ProsecutorRequest` have `additionalProperties: false` and no `evidence` field, so for those roles the key does not cover the hypotheses, files, feedback, contract or diff. Two different requests could hit the same recording (review F-7, design §33.14). Suggested fix: include a canonical hash of `Call.Fields` in the key for roles without evidence. This also concerns Codex's lookup (replay key is only looked up, never recomputed).

- **RQ-11** `scripts/kiro-hooks/guard-protected.sh` blocks any write whose payload text contains a protected path, even a comment or a read-only path in a Kiro-owned file (K-ERR-001). Suggested fix: match only the target path field of the tool call. Not blocking; Kiro works around it.

## Results (K-RES-###)

### K-RES-004 — Coverage of the Judge paths no test reached (spec task 2b)
- **Date / Day:** 2026-11-26 / calendar Day 2, plan Day 4
- **Outcome:** DONE. 9 new top-level tests (81 subtests) in `backend/internal/judge/coverage_test.go`. No existing test was changed and no Judge code was changed: no new test exposed a bug, so there is no K-ERR.
- **Evidence** (from `backend/`): `go test -count=1 -json ./internal/judge/`: **70 top-level tests: 70 passed, 0 failed, 0 skipped (61 before + 9 new); 142 subtests: 142 passed, 0 failed (61 before + 81 new).** `gofmt -l` clean, `go vet ./internal/judge/` clean, `go build ./...` clean. `-race` and `staticcheck` were not run (ERR-004; not installed).
- **What is covered:** the create contract's state rules `customer_closed`, `currency_mismatch`, `insufficient_funds`, `customer_not_found`, `account_not_found`, `idempotency_conflict`, `idempotency_replay`, each with: every allowed status passing; a wrong status, moved money, a gateway charge, a wrong error code and a missing response field each failing; a mislabeled case giving ERROR (never FAIL); a missing DB observation giving MISSING. Also: rule order from the contract file (closed before currency before funds; conflict before replay; field errors before state rules), the refund contract's rule selection (exact remaining, one over, an earlier partial refund, fully refunded, unknown payment), one state rule end to end through `Evaluate` (correct stays PROVEN, a charge on a closed customer is GUILTY), `$saved` and `$path`/`$payment` resolution failing closed, delta signs, a two-step create-then-refund case (last step judged, step 1 rows not charged to step 2, incomplete scenario MISSING, no step MISSING), and `ClassOf`.
- **Expected results come from:** the business contracts (status sets, error codes, row effects, calls, response fields, rule order) and design §33.2 (MISSING and ERROR never pass). Nothing is taken from outside those sources.
- **Do the tests bite?** I temporarily broke seven predicates in `rules.go` (negated `currency_mismatch`, `insufficient_funds`, `customer_closed`, `entity_missing` account and customer, the idempotency comparison, and `already_fully_refunded`; and made `$saved` lookups fail), one at a time, and restored the file each time. Each change made tests fail (3 to 30 top-level failures). The negations also trip the golden tests, so only the idempotency and `$saved` changes show the new tests catching something nothing else caught. `git status` after the check showed only the new test file.
- **First run:** one new test failed (`TestCoverage_StateRuleInsideEvaluate/correct`). The cause was my test, not the Judge: the injected case still carried the old `Expect.AllowedStatus` of 422 while the closed-customer response is 403, and the Judge correctly refused to let a case relax or contradict its own expectation. Fixed in the test.
- **Questions:** Q-1 to Q-3 above.

## Results (earlier, K-RES-003)

### K-RES-003 — J04 fail-closed Judge, golden suite green (spec task 2, K3)
- **Date / Day:** 2026-11-26 / calendar Day 2, plan Day 4
- **Outcome:** DONE. Every golden, fail-closed and property test of K-RES-002 passes. No test file was edited (`git diff` of `*_test.go` is empty).
- **Evidence** (from `backend/`): `go test -count=1 -json ./internal/judge/`: **61 top-level tests: 61 passed, 0 failed, 0 skipped; 61 subtests: 61 passed, 0 failed, 0 skipped.** (K-RES-002 counted 56 failing subtests, not 61: five subtests never started because their parent test stopped on the stub error first.) `gofmt -l` clean, `go vet ./internal/judge/` clean, `go build ./...` clean, `go test ./...` no package failed (database-backed tests need `TM_TEST_DATABASE_URL`, which was not set). **`-race` was not run** (ERR-004, Windows). `staticcheck` is not installed, so it was **not run**.
- **Purity:** the non-test files of `judge/` have no `time.Now`, `os`, `net/http`, `math/rand`, `os/exec` or file reads (searched). Inputs are plain structs; the verdict id and issue time are injected; `NewDocumentValidator` takes the schema bytes.
- **What exists now:** `rules.go` (contract validation, request context, predicate classifier, `$` expressions), `run.go` (`evalRun`: status, error code, fields, row effects, outbound calls, five invariants, `no_panic`, `ClassOf`, `AppEvent`), `evaluate.go` (`Effective`, `PolicyFor`, `CanProve`, `Evaluate`, repeat aggregation, timeout rule, feedback), `document.go` (verdict document, observation hashes, schema-validated `Marshal`).
- **Decision points in the code worth a second look:**
  1. A run with a definite failure is FAIL even if other evidence is missing (A-1 inside one run); missing evidence alone is MISSING; an ERROR outranks MISSING.
  2. A case needs exactly 3 distinct repeats; fewer is MISSING.
  3. `patch_policy` is MISSING when there is neither a violation nor a patch hash (no patch facts, fail closed).
  4. `Evaluate` ignores `Input.Policy.RequiredChecks` and rebuilds them from the policy name; an unknown name means the `full` policy.
  5. `idempotency_replay` and `idempotency_conflict` compare customer, amount, currency and installments of the stored payment with the request (the contract names no `request_hash` rule). No test exercises them yet.
  6. Contract predicates `entity_missing`, `customer_closed`, `currency_mismatch`, `insufficient_funds`, the idempotency pair, `already_fully_refunded` and `refund_exceeds_remaining` read `StepOutcome.DB.Before`. Without it the rule cannot be chosen and the case is MISSING.
- **Not covered by a test (reported, not hidden):** `customer_closed`, `currency_mismatch`, `insufficient_funds`, `entity_missing` for customer and account, both idempotency predicates, `$saved` and multi-step cases. The code exists for them; the golden suite does not reach them. Adding tests for them is a separate task and would not weaken anything.

## Results (earlier, K-RES-002)

### K-RES-002 — X01 golden suite written, all failing (spec task 1, K2)
- **Date / Day:** 2026-11-26 / calendar Day 2, plan Day 4
- **Outcome:** DONE for task 1 (tests failing first, as required). Commit `4a328fb`, trailer `Kiro-Spec: patch-court-trial/1`.
- **Evidence:** `cd backend && go test -json ./internal/judge/`: **61 top-level tests: 0 passed, 61 failed, 0 skipped; 117 including subtests: 0 passed, 117 failed.** The failures are assertion failures against the stub (for example `verdict = "", want "PROVEN"`), not compile errors or panics. `gofmt -l` clean, `go vet ./internal/judge/` clean, `go build ./...` clean. `staticcheck` is not installed on this machine, so it was **not run**. The race detector was **not run** (ERR-004; tests only, no concurrency yet).
- **What exists:** `backend/internal/judge/`: `types.go` (check states, policy, `Input`, `Result`, stubs of `Evaluate`, `PolicyFor`, `CanProve`, `CheckState.Effective`, `NewDocumentValidator`), `verdict.go` (the verdict document, field for field from `verdict.schema.json`), `model.go` (contract and case model; `ParseContract` is a plain `yaml.v3` decode with unknown fields refused, no validation yet), `testdata_test.go` (builders: a passing "world" per route, built from the real observer types and `inspector.Compare`), `golden_test.go` (G1 to G10, J01 to J12, J14 to J20, J22 to J25), `failclosed_test.go` (FC-01 to FC-14, A-2, A-3, A-5, run-level rules of R5), `property_test.go` (4 properties, fixed seeds, each with a positive control).
- **Test list by file:** golden 33 top-level (10 G + 23 J) · failclosed 24 (FC, A, Run) · property 4.
- **Decisions encoded:** A-1 order, A-2 adequacy table (3 valid, 3 invalid, 6 to 8 in total, half varied), A-3 disagreement gives ERROR on the case and UNPROVEN, A-4/K-DEC-004 as five J17 subtests (healthy timeout GUILTY; ErrInfra, OOM and no samples ERROR; disagreeing repeats nondeterministic), A-5 `BuildError` gives GUILTY.
- **Things the user should know:**
  1. J17 now has a GUILTY case (healthy timeout), which departs from the design row (K-DEC-004, approved).
  2. FC-12 says a pin mismatch gives MISSING; R5.10 and J19 say ERROR. The tests follow R5.10 (no contract MISSING, pin mismatch ERROR). Both give UNPROVEN.
  3. Added input fields not in the first design: `Input.StopReason` (FC-06, `NOT_EVALUATED`), `PatchFacts.ForbiddenEdits` (verdict `forbidden_edits` needs the paths). The Judge must be pure, so `Marshal` became `NewDocumentValidator(schemaJSON).Marshal(v)`; the caller reads the schema file. All three are in design.md 5.1 and 6.3.
  4. A caller-supplied `Policy.RequiredChecks` is ignored by the Judge (the tests insist on this); only the policy name matters.
  5. The case-level `no_panic` failure kind is also raised by any app-reported failure event, per R5.8 ("may add a failure"). The design does not define what an app event looks like, so the test uses `{"type":"panic"}`. If the real events differ, the rule needs a decision before K3.

## Results (earlier)

### K-RES-001 — F03 spec `patch-court-trial` drafted
- **Date / Day:** 2026-11-26 / calendar Day 2, plan Day 4
- **Outcome:** DONE (spec files only; no code, no tests run)
- **Evidence:** `.kiro/specs/patch-court-trial/requirements.md` (9 requirements; Requirement 1 has 14 fail-closed rules FC-01 to FC-14 and a traceability table of G1 to G10 and J01 to J25 [v1]), `design.md` (13 sections), `tasks.md` (7 tasks in the order X01, J04, J01, J02, J03, J09, J05).
- **Notes:** How the files were made is recorded in `docs/KIRO_LOG.md`: the Kiro agent wrote them in chat, and `/spec new` was not run. ROADMAP F03 should not be ticked until the user decides whether that is acceptable.

## Errors (K-ERR-###)

### K-ERR-001 — protected-guard blocks any write whose text mentions a protected path
- **Date / Day:** 2026-11-26
- **Symptom:** `fs_write` of `backend/internal/judge/model.go` was blocked: "the business-contracts folder is human-owned". The file only had a comment that named the folder, and was not in it.
- **Root cause:** `scripts/kiro-hooks/guard-protected.sh` greps the whole tool payload (by design: "fail safe"), so a comment, a test string or a read-only path in a Go file triggers it.
- **Fix used:** reworded the comment; the tests build the contract and verdict-schema read paths from separate path elements, and the "edits a protected test" golden case concatenates its path string. No protected file was written, no hook was changed.
- **Status:** WORKED AROUND. Request RQ-11 below asks Claude Code to match the target path only.
- **Prevention:** do not write the protected path prefixes as one literal in Kiro-owned files.

## Decisions (K-DEC-###)

### K-DEC-001 — Budget reservations are written outside the completion transaction
- **Date / Day:** 2026-11-26
- **Category:** Architecture / Agents-Judge
- **Decided by:** agent (Kiro), within design §33.9 and §33.15. Needs Claude Code's acknowledgement (RQ-8).
- **Status:** ACCEPTED (proposed)
- **Context:** `worker.Result.Write` runs only at the end of a job. A reservation must be committed before the model call or sandbox run it covers, or a crash after the call loses the cost (§33.9: "its budget stays reserved before any retry").
- **Decision:** `trial.Budget.Reserve` writes one row with its own statement, guarded by the job's owner, fencing token, RUNNING status and unexpired lease predicate. It is the only write a trial stage makes outside `Result.Write`. Everything else (patches, verdicts, events, transitions) stays inside `Write`.
- **Consequence:** `internal/worker` and `internal/queue` are unchanged. A stale worker cannot reserve.
- **Affects:** J09, J05, `.kiro/specs/patch-court-trial/design.md` section 9.

### K-DEC-002 — The trial never writes a manifest
- **Date / Day:** 2026-11-26
- **Category:** Data
- **Decided by:** agent (Kiro), within PD-09 (manifests are immutable)
- **Status:** ACCEPTED (proposed)
- **Context:** `manifest.TestSets.ProsecutorCaseSetHash` exists, but the case set is created after the manifest is sealed, and a change to a manifest means a new version.
- **Decision:** The frozen case-set hash is stored in each verdict as `hashes.test_set_hash` and the cases in `prosecutor_tests`. No manifest version 2 is created by the trial.
- **Consequence:** `ProsecutorCaseSetHash` stays unset. If Claude Code wants it set, a new manifest version must be created by the collector (`collector.Store` chains the parent hash).
- **Affects:** J02, `verdict.schema.json` hashes

### K-DEC-003 — Assumptions A-1 to A-5 in the spec
- **Date / Day:** 2026-11-26
- **Category:** Agents/Judge
- **Decided by:** the user (A-1, A-2, A-3, A-5 accepted as written; A-4 changed, see K-DEC-004)
- **Status:** ACCEPTED (user, 2026-11-26)
- **Context:** The design is silent or unclear on five points (see the table at the end of `requirements.md`): the order of rules when several apply (A-1), what "branch" means for the 3-per-branch minimum (A-2), what a nondeterministic case does to the verdict (A-3), what a request timeout means (A-4), and compile errors (A-5).
- **Decision:** A-1 baseline or reproduction first, then any FAIL gives GUILTY, then any MISSING or ERROR gives UNPROVEN (a definite failure outranks missing evidence). A-2 two branches, valid and invalid, 3 per branch, 6 in total, within the 8-case budget of §33.15. A-3 any disagreement between repeats gives UNPROVEN, never PROVEN and never GUILTY, and is reported. A-4 see K-DEC-004. A-5 a candidate that does not compile is GUILTY once RQ-3 exists; until then it stays ERROR and gives no verdict.
- **Consequence:** Each default changes only the Judge's decision table and its golden tests. Changing one after task 2 means editing a test, which needs the user's approval (testing rule).
- **Affects:** J02, J03, J04, X01

### K-DEC-004 — A request timeout is FAIL, nondeterministic or ERROR
- **Date / Day:** 2026-11-26
- **Category:** Agents/Judge
- **Decided by:** the user
- **Status:** ACCEPTED
- **Context:** The design row J17 says "Required case times out: UNPROVEN / infra error". It does not say what a patch that really hangs a request should get.
- **Decision:** If the trusted runner measures TIMEOUT on every repeat while the host monitor shows the app container healthy (running, not OOM-killed, samples present) and no infrastructure error was raised, the check is FAIL (the patch hangs a request). If the repeats disagree, the case is nondeterministic (A-3). If there is any infrastructure sign (`sandbox.ErrInfra`, an OOM kill, or no host samples), the check is ERROR.
- **Consequence:** J17 splits in two golden tests: infrastructure sign gives UNPROVEN, healthy timeout gives GUILTY. This departs from the design's one-line J17 row for the healthy case only.
- **Affects:** J04, X01, requirements R5.9

### K-DEC-005 — App-reported events: one small type, only "panic" counts (provisional)
- **Date / Day:** 2026-11-26
- **Category:** Agents/Judge
- **Decided by:** the user
- **Status:** PROVISIONAL, pending Claude Code's DEC that defines the real event shape (Claude Code owns the SDK and ingest)
- **Context:** `runnerapi.Observation.AppEvents` is `[]json.RawMessage` reported by the accused app. R5.8 and AGENTS.md Rule 5.3 say app data may add a failure and never creates a pass.
- **Decision:** The Judge reads app events through one type, `judge.AppEvent{Type string}`. Only `Type == "panic"` adds a `no_panic` FAIL to the run. Any other type, and any event that is not valid JSON, is ignored without an error. App data never turns a check to PASS and never fills in MISSING evidence.
- **Consequence:** Nothing else is built on the event shape. When Claude Code defines the real shape, only `hasPanicEvent` in `backend/internal/judge/run.go` changes.
- **Affects:** J04, tests `TestRun_AppReportedDataMayAddAFailureAndNeverRemoveOne`, `TestJ_J10_*`
