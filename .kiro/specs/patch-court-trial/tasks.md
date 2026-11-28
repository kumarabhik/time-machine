# Tasks: patch-court-trial

Order: **X01 golden tests, J04, J01, J02, then J03, J09, J05** (tasks 1 to 7). Tasks 1 to 4 are Kiro steps K2 to K5 in `docs/KIRO_TASKS.md`; tasks 5 to 7 are K6, K7 and K8.

Requirements: `requirements.md` (R1 to R9, rules FC-01 to FC-14). Design: `design.md` (sections 5 to 13).

## Rules for every task

- Test first for Judge, patch and state-machine code. Never weaken, skip or delete a test to make it pass.
- Edit only `backend/internal/judge/`, `backend/internal/patch/`, `backend/internal/trial/`, `.kiro/specs/patch-court-trial/`, `docs/KIRO_LOG.md` and `docs/KIRO_STATUS.md`. Never edit `tests/golden/`, `demo/protected-tests/`, `demo/holdouts/`, `contracts/`, `go.mod` or `go.sum`.
- Before each commit: `gofmt -l`, `go vet ./...`, `staticcheck ./...`, `go test ./internal/judge/ ./internal/patch/ ./internal/trial/` from `backend/`. The race detector does not build on this Windows machine (ERR-004); run `go test -race` in the `golang:1.26-bookworm` container as described in RES-027 before marking a task done.
- Tests that need a database use `TM_TEST_DATABASE_URL` and a fresh database per test.
- Commit trailer: `Kiro-Spec: patch-court-trial/<task number>`, for example `patch-court-trial/2.4`. Cite the design § in the message.
- After each task: a dated entry in `docs/KIRO_LOG.md` and a `K-RES-###` entry with the exact test counts in `docs/KIRO_STATUS.md`.
- Report results exactly ("14 passed, 2 failed"), never "should pass".

## Blockers (requests in `docs/KIRO_STATUS.md`)

| Task | Blocked by | Effect |
|---|---|---|
| 3.8 | RQ-4 `repository.Tree` | production `Files` only; tasks 3.1 to 3.7 use a fake |
| 6.6 | RQ-5 | cross-stage counting only |
| 7.9 | RQ-1, RQ-2, RQ-8, RQ-10 | the trial handler cannot run end to end in the worker until Claude Code does them; the handler is fully tested with fakes first |

## Tasks

- [ ] 1. X01: golden suite, written failing first (K2). Requirements: R1, R9.5
  - [ ] 1.1 Create the `judge` package skeleton: the types of design 5.1 and `Evaluate` as a stub that returns the empty verdict `""`, so every test fails, including those that expect UNPROVEN. It must compile.
  - [ ] 1.2 Write test builders in `judge/testdata_test.go`: a contract from `contracts/business/payments-create.yaml` and `payments-refund.yaml` (read with `ParseContract`), and constructors for `replayengine.ScenarioOutcome`, `inspector.Diff` and `mockrec.Recording` so a test states one behaviour in a few lines.
  - [ ] 1.3 `golden_test.go`: G1 to G10 as table tests. Copy the expected verdicts from design §32.10 exactly. Test names cite the row (`TestGolden_G7_DoubleCreditOnRefund`).
  - [ ] 1.4 The v1 J rows of design §33.19 (J01 to J12, J14 to J20, J22 to J25; not J13 and J21) as `TestJ_Jnn_*`, expected results as in the traceability table of `requirements.md`.
  - [ ] 1.5 `TestFailClosed_FC_nn` for FC-06 to FC-14, which have no row in the design tables.
  - [ ] 1.6 Property tests (`testing/quick`, fixed seed): missing evidence never yields PROVEN; a human decision never changes a verdict; an unknown check state never passes; the same input always gives the same verdict.
  - [ ] 1.7 Run `go test ./internal/judge/`. Expect every test to fail. Record the exact count in `docs/KIRO_STATUS.md`. Commit the tests only.

- [ ] 2. J04: fail-closed Judge (K3). Requirements: R1, R5, R8.2, R8.3, R9.1
  - [ ] 2.1 `ParseContract` and the case model: `yaml.v3` with `KnownFields(true)`, schema validation test against `contract.schema.json`, errors for unknown predicates and a missing final `otherwise` rule.
  - [ ] 2.2 The predicate classifier (`RuleFor`): `malformed_json`, `field_invalid`, `installments_exceed_amount` through `jsonschema/v6`; the state predicates from `DB.Before`; a table test over the T01 to T14 inputs against the expected rule ids.
  - [ ] 2.3 `EvaluateRun`: status, error code, required fields, `$` expression resolution (R5.2, R5.1).
  - [ ] 2.4 Row effects from `inspector.Diff` (R5.3, R5.4): `unchanged`, `inserted`, `updated`, `deleted`, `where`, `delta`, `values`; unlisted tables are `unchanged`.
  - [ ] 2.5 Outbound calls from `mockrec.Recording` and the five named invariants (R5.5, R5.6).
  - [ ] 2.6 `ClassOf`, `no_panic`, timeout as ERROR, OOM from `Host`, app data adds failures only (R5.7 to R5.9).
  - [ ] 2.7 Check derivation and repeat aggregation: the table of design 6.1, `deterministic_repeats`, the case list `NondeterministicCases`.
  - [ ] 2.8 `PolicyFor`, `CanProve` and the decision order of design 6.2 (FC-01 to FC-05, FC-09, FC-10, FC-12 to FC-14).
  - [ ] 2.9 `Marshal`: the verdict document, all seven dimensions, schema validation with `jsonschema/v6` (FC-11); `Feedback` with `holdout failed` only for holdouts.
  - [ ] 2.10 Make every test of task 1 pass without editing any of them. Run gofmt, vet, staticcheck, `go test ./internal/judge/ -race`. Record the exact result.

- [ ] 2b. Coverage of the Judge paths that the golden suite does not reach (added after K3). Tests only, in `judge/coverage_test.go`. Expected results come only from design §32.10, §33.2, §33.19 and the business contracts; anything the design does not say is a question in `docs/KIRO_STATUS.md`, not a guess.
  - [x] 2b.1 Contract rules that read the fixture state: `customer_closed`, `currency_mismatch`, `insufficient_funds`, `entity_missing` (customer, account), `idempotency_replay`, `idempotency_conflict`, plus rule order and the missing-DB case.
  - [x] 2b.2 `$saved` resolution and multi-step cases (expectations apply to the last step; an incomplete scenario is MISSING).
  - [x] 2b.3 Judge code changes only if a new test exposes a real bug, logged as a K-ERR.

- [ ] 3. J01: patch applier (K4). Requirements: R2
  - [x] 3.1 Glob matcher with `*` and `**`, table-tested (`payment/*.go`, `**/*_test.go`, `vendor/**`).
  - [x] 3.2 Path policy: absolute, `..`, backslash, symlink mode, always-blocked before editable (G6, G9, J11 paths).
  - [x] 3.3 Exactly-once search and replace; atomic apply on an in-memory workspace; empty and comment-only sets.
  - [x] 3.4 `go/parser` check and the vendor import check (`vendor/modules.txt`).
  - [x] 3.5 `TreeHash`, `PatchHash` (`"sha256:" + sandbox.PatchHash`), determinism test.
  - [x] 3.6 Literal warning with `go/ast` (G5 case: `amount == 1000 && installments == 0` warns; `installments <= 0` also contains a captured literal and still only warns).
  - [x] 3.7 Property test: any rejected edit set leaves the base files byte-identical and returns no overlay.
  - [x] 3.8 Production `Files` on `repository.Tree` (blocked by RQ-4). Skipped, and reported as skipped, until then.

- [ ] 4. J02: case validation, freeze, adequacy (K5). Requirements: R3, R8.5
  - [x] 4.1 `ValidateCases`: `ProsecutorCase` schema, contract rule consistency, stateless predicate check, rejection reasons (R3.1 to R3.4).
  - [x] 4.2 The varied-case decision from the manifest's failing step, ignoring `varies_from_capture` (R3.5).
  - [x] 4.3 `Adequacy`: boundaries 2/3, 5/6, 8/9 and the 50% rule (R3.6).
  - [x] 4.4 Freeze: `prosecutor_tests` insert, second freeze is a no-op, `test_set_hash` stable (R3.7, R3.8); real tm-db test.
  - [x] 4.5 Sealed suite loaders: protected suite and holdouts read from the registration paths, digest-checked against the manifest, kept in memory only; a mismatch gives an error and loads nothing (R5.10, R8.5).

- [ ] 5. J03: execution with repeats (K6). Requirements: R4
  - [ ] 5.1 A `Runner` interface owned by `trial` (`ReplayScenario`'s signature) with the real engine as its implementation and a fake for tests.
  - [ ] 5.2 Scenario builder for a case: run IDs matching `stages.jobRun`, generation from the fencing token, request defaults, determinism env, mock plan (R4.3, design 8.2). Test that every run ID is unique and matches the pattern.
  - [ ] 5.3 Three repeats per case, at most 2 at once, output order independent of timing (R4.1, R4.2, R4.6). Note (DEC-038, design §35.2): the order of the cases rotates from one repeat to the next, so a leak between cases shows up as NONDETERMINISTIC; the sandbox side (one sandbox per slot per repeat, database swap per case) is roadmap S09, built by Claude Code, and this task waits for it.
  - [ ] 5.4 NONDETERMINISTIC aggregation and the infra and admission paths (R4.4, R4.7).
  - [x] 5.5 Persist `sandbox_runs` and `test_executions` rows (real tm-db test). Done in the verify stage's completion transaction from `judge.Result.Runs` (RES-069).

- [ ] 6. J09: global budget (K7). Requirements: R7, R1 FC-06 — built on main in `internal/budget` (RES-078); 6.1 to 6.5 done, 6.6 partial (tokens not recorded).
  - [ ] 6.1 `Budget.Reserve` with the advisory lock, cap check and lease predicate in one statement (design 9). **On hold (DEC-041, design §35.5, roadmap A09):** the agent budget counts provider requests, not calls (one unit per request sent, a reservation of min(6, remaining) sent as `meta.max_provider_requests`, charge of max(1, used) from `meta.provider_requests`). J09 waits for the user's contract change; nothing is built before it.
  - [ ] 6.2 `Used`, `Uncertain`, `Release`; a retry with the same key reuses the row.
  - [ ] 6.3 Deadline from `investigations.started_at`, with the injected clock; context deadline for stages.
  - [ ] 6.4 Concurrency test: 20 goroutines never exceed a cap; a stale fencing token and an expired lease are refused.
  - [ ] 6.5 Budget stop path: `ErrBudget` becomes an `error` event and UNRESOLVED, with earlier rows kept.
  - [ ] 6.6 Count experiments from `sandbox_runs` until RQ-5 is done; record tokens from response metadata (R7.8).

- [ ] 7. J05: the trial job (K8). Requirements: R6, R7, R8
  - [x] 7.0 (K-DEC-011) `trial.New(Config)` and the interfaces `Agents`, `Scenarios`, `CaseRunner`, `Files` (design 10.4); the case runner is J03 and the budget is J09, both injected or interim.
  - [x] 7.1 `Handler()` dispatch on `lease.StageID`; wrong-state check is `worker.Permanent`.
  - [x] 7.2 `defense` stage: reserve, call the Defense, apply the patch, store the patch, rejected patch gets a GUILTY verdict.
  - [x] 7.3 `prosecute` stage: call the Prosecutor with the first candidate's diff, validate, freeze, Move to VALIDATING.
  - [x] 7.4 `verify` stage: re-apply and check the tree hash, run all cases, `judge.Evaluate`, write the verdict.
  - [x] 7.5 Transitions and next jobs (design 10.1 table), idempotent enqueue keys.
  - [x] 7.6 Events `agent_message`, `patch`, `case_result`, `verdict`, `budget` with provenance and recording origin (R6.8).
  - [x] 7.7 Failure paths: `RECORDED_RESPONSE_UNAVAILABLE`, budget stop, cancel race, lease loss, infra error.
  - [x] 7.8 End-to-end test on tm-db with a fake agent service and a fake runner: attempt 1 GUILTY (the double-credit fake fix), attempt 2 PROVEN; separately UNPROVEN ends the loop, and three GUILTY end in UNRESOLVED.
  - [ ] 7.9 Hand-off: confirm RQ-1, RQ-2, RQ-8 and RQ-10 in `docs/KIRO_STATUS.md` and tell the user that Claude Code can register `trial.Handler()` and set `TrialInstalled`.
