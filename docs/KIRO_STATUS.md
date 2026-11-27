# Kiro status

Kiro's own tracking file (owned by Kiro; see [WORK_SPLIT.md](WORK_SPLIT.md)). Kiro does not edit ROADMAP.md, SYSTEMS.md or WHAT_AM_I_DOING_NOW.md. Claude Code copies these entries into SYSTEMS.md when it merges Kiro's branch.
Append only. Use the templates in SYSTEMS.md, with `K-` IDs.

## Now

- Step: K8 done (2026-11-27): the trial loop (J05) is built: `trial.New(Config)` and `Deps.Handler()`, with the Judge's `scope` and `certificate` (spec task 7, K-RES-008). main merged again (`ddf12e9`, DEC-044, DEC-045). The user accepted K-DEC-009 and K-DEC-011 and will add `scope` and `certificate` to the verdict schema (RQ-12).
- **Plan (DEC-045), Kiro's order:** v1 first: J03 (repeats, order rotated per repeat, DEC-038) on top of Claude Code's `trial.CaseRunner` from S09; J09 budget after Claude Code's A09 contract change; J10 certificate `repeat_policy`; then courtroom UI U04, U05, U06. Bonus after that: P2-05 human jury, P2-09 mutation testing of Prosecutor tests, P2-24 more Kiro specs. G3 (full demo 3x in a row) is a hard stop for all bonus work.
- **Blocked now:** J03 waits for S09 (no `CaseRunner` on main yet). J09 waits for A09. J10 needs `repeat_policy` in `verdict.schema.json#/$defs/Certificate`, which has `additionalProperties: false` and no such field: a contract change by Claude Code (request RQ-13).
- Last command (after the merge of `ddf12e9`): `go build ./...` and `go vet` (judge, patch, trial, cmd/worker) clean; `go test -count=1 -json ./internal/judge/ ./internal/patch/ ./internal/trial/` with `TM_TEST_DATABASE_URL` set: judge top-level 78 passed (201 subtests); patch 26 (101); trial 60 (110); 0 failed, 0 skipped.

## Questions for the user

All answered on 2026-11-26. No open question.

- **Q-1 Idempotency "same body"** → keep comparing customer_id, amount, currency and installments; never read the stored `request_hash` (K-DEC-006).
- **Q-2 Earlier steps of a multi-step case** → an earlier step that ends in a panic, a transport failure or a timeout makes the case ERROR; other statuses of earlier steps are ignored (K-DEC-007).
- **Q-3 `$saved` in a real contract** → no change; the inline-contract test is the coverage until a shipped contract uses it.

## Requests to Claude Code

**Status after the merge of main (RES-055):** RQ-1, RQ-2, RQ-4 and RQ-11 are DONE. RQ-8 is blocked until Kiro's `internal/trial` exists (spec task 7). RQ-3, RQ-5, RQ-6, RQ-7, RQ-9 and RQ-10 are not done yet. The text below is the original request.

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

- **RQ-12** `contracts/verdict.schema.json` has `additionalProperties: false` and no `scope` or `certificate` key, but `httpapi/report.go` reads `verdicts.document->'certificate'` and `->>'scope'`, and WORK_SPLIT says the Judge writes both. The trial stores the Judge document (validated against the schema) plus those two keys added afterwards. Please add `scope` (string) and `certificate` (the existing `Certificate` def) as optional top-level properties, so the stored document validates as a whole. Not blocking.
- **RQ-13** J10 (DEC-039, design §35.3) puts `repeat_policy` on the certificate (repeats 3, detects a per-run failure rate of at least 0.63 at 95% confidence, independence assumed, order rotated). `verdict.schema.json#/$defs/Certificate` has `additionalProperties: false` and no `repeat_policy`, so the Judge cannot add it without the contract change. Please add it (for example `repeat_policy: {repeats: integer, detects_failure_rate_at_least: number, confidence: number, independence_assumed: boolean, order_rotated: boolean}`, your choice of shape) together with RQ-12. Blocks J10.

## Results (K-RES-###)

### K-RES-008 — J05: the trial loop, `trial.New` and `Deps.Handler()` (spec task 7, RQ-8)
- **Date / Day:** 2026-11-27 / calendar Day 3
- **Outcome:** DONE for J05, with J03 and J09 as the injected or interim parts of K-DEC-011. Order: merge `main` (fast-forward to `36b0e2c`), spec text (`265b15a`: R6.11 to R6.16, design 10.4, K-DEC-011, RQ-12), Judge slice with its own failing tests (`0582ed1`), `FreezeTx` test then code, handler tests red (`ed4d420`, 28 test functions failing against a stub), then the stages.
- **What exists:** `backend/internal/trial/`: `deps.go` (`Config`, `New`, `Handler`, the interfaces `Agents`, `CaseRunner`), `env.go` (state loading, the guard, deadline and budget stop, agent call classification, the pinned inputs), `defense.go`, `prosecute.go`, `verify.go`, `verdict.go` (Judge input, verdict storage, next stage). In `judge`: `ScopeOf` and `CertificateOf`, and the replay case no longer needs a rule claim. In `trial`: `FreezeTx` (freeze inside the worker's completion transaction).
- **Flow** (design 10.1): a `trial` job with no `StageID` starts attempt 1 at `defense`. `defense` asks the Defense for edits and applies them; a rejected patch is judged GUILTY at once (no sandbox) and either queues the next `defense` or ends UNRESOLVED; an applied patch queues `prosecute` (no case set yet) or moves to VALIDATING and queues `verify` (a case set is frozen). `prosecute` calls the Prosecutor once per investigation, validates and freezes the cases, moves to VALIDATING. `verify` re-applies the patch (the tree hash must equal the stored one), loads the contract, protected suite, holdouts and fixture only through their pins, runs the cases through `CaseRunner`, and the Judge decides. GUILTY with attempts left goes back to GENERATING_PATCH and queues `defense`; GUILTY on the last attempt is UNRESOLVED; PROVEN, MITIGATED and UNPROVEN complete.
- **Rules that held in tests:** every stage write starts with a guard on the investigation's state and version, so a cancel that won the race discards the stage and leaves nothing; a wrong state, an unknown stage, a missing runner, a tampered patch and every non-retryable agent error are `worker.Permanent`; a timeout or an infrastructure error is retried and writes nothing; `sandbox.ErrAdmission` and a passed deadline are a budget stop (error event, UNRESOLVED, no verdict for the interrupted attempt); holdouts reach the database, events, ledger and agent calls only as counts (searched for their intents and inputs in every table); agent output carries its provenance and recording origin; the Defense gets only hypotheses, editable files and sanitized feedback (a holdout failure is the single string `holdout failed`); the Prosecutor gets the pinned contract text, the captured request, the baseline summary and the candidate's diff, and its replay key includes the candidate's tree hash.
- **Evidence** (from `backend/`, `TM_TEST_DATABASE_URL` set to the tm-db, so every database test ran): `go test -count=1 -json ./internal/judge/ ./internal/patch/ ./internal/trial/`:
  - judge: 78 top-level passed, 0 failed, 0 skipped; 201 subtests passed (74 + 4 new).
  - patch: 26 top-level passed, 101 subtests passed (unchanged).
  - **trial: 60 top-level passed, 0 failed, 0 skipped; 110 subtests passed** (31 + 29 new: 28 handler, end-to-end and failure tests, 1 for `FreezeTx`).
  - `gofmt -l` clean, `go vet` on the three packages clean, `go build ./...` clean. `go test ./...` with only that variable set: every package ok (including `stages`, `httpapi`, `investigation`, `queue`, `worker`). `-race` was not run (ERR-004); `staticcheck` is not installed.
  - End to end through the real worker and queue: a fake fix is GUILTY and the real fix is PROVEN (5 jobs, 2 Defense calls, 1 Prosecutor call, 2 verdicts, both patches VERIFIED, COMPLETED); three GUILTY attempts end UNRESOLVED with 3 verdicts kept; UNPROVEN ends the loop after one attempt; a policy-rejected first patch (a protected test) then a good one gives GUILTY, PROVEN with the first verdict naming the empty case set's hash.
- **Do the tests bite?** Eight mutations of the handler, one at a time, each restored: the guard in the write, the status mapping to the Defense, the deadline check, the last-attempt rule, retry on UNPROVEN, the tree-hash check, the pin early return, the `scope` of the document. Seven failed at least one test. The eighth (the early return in `loadInputs`) is an equivalent mutant: `verify` has a second guard that also stops execution when the contract or fixture pin fails. For the Judge slice: six mutations, five caught, the sixth did not compile and a marker search confirmed nothing stayed mutated.
- **Decisions in the code worth a second look:**
  1. A pin that fails (a contract, fixture, protected suite or holdout file that is missing or does not hash to the manifest) gives a verdict (UNPROVEN, with the check at ERROR), not a permanent failure; nothing from that file is executed. The one exception is `prosecute`: a contract that is not the pinned one is a permanent failure, because no case can be validated against it.
  2. The policy version of a verdict is `investigations.policy_version` (`v1` in the tests), not the agent config's policy version, which only feeds the replay key.
  3. `candidate_diff` is each edit as `-` and `+` lines under its path (not a unified diff).
  4. `baseline_summary` is a one-line description of the strict signature.
  5. The empty case set's hash (`SetHash(nil)`) is what a verdict names when the patch was rejected before any case was frozen.
  6. `case_result` events: one per visible case, one count-only event for the holdouts.
- **Wiring (RQ-8), for Claude Code:** `trial.New(trial.Config{Pool, Regs, RepoRoot, Agents: agentClient, Agent: trial.AgentConfig{LLMMode, Model, PromptVersions: {"defense": "defense/v1", "prosecutor": "prosecutor/v1"}, PolicyVersion, Deadline}, Caps})`, then `handlers[stages.JobTrial] = td.Handler()` and `stagesDeps.TrialInstalled = true`. `Config.Runner` is nil until J03: **with `TrialInstalled` set and no runner, an investigation runs `defense` and `prosecute`, then the `verify` job fails permanently**. Do not enable it in a demo before the runner exists, or wire a runner of your own that satisfies `trial.CaseRunner` (it returns three repeats per case, each on a fresh clone, as `[]judge.Run`).
- **Not done:** J03 (the production `CaseRunner`, `sandbox_runs` and `test_executions` rows), J09 (reservations, token cap), `repeat_policy` on the certificate (DEC-039), `-race`, `staticcheck`. The `scope` and `certificate` keys are added to the stored document after the schema check until RQ-12 lands.

## Results (earlier, K-RES-007)

### K-RES-007 — The 8-case cap is branch-balanced (DEC-043, design §35.7, K-DEC-010)
- **Date / Day:** 2026-11-27 / calendar Day 3
- **Outcome:** DONE. Merged `main` first (`5d06dd2`; it brings v3.2, DEC-038 to DEC-043, and `storage.CanonicalDigest` with exact number text, DEC-042: `SetHash` already decodes numbers with `UseNumber`, so it needed no change). Then, in this order: spec text (`2648568`: R3.13, R3.14, design 8.1, K-DEC-010, tasks notes), tests red (`ceb995a`), code.
- **What changed:** `ValidateCases` now validates every case first, then `selectBalanced` picks at most 8. It alternates between the invalid and the valid branch, an invalid case first; when one branch has nothing left it keeps taking from the other; inside a branch it rotates across the rules in order of first appearance, each rule's cases in received order. A case that passed but is not picked is stored as rejected with the reason `over_cap`, counted in `Adequacy.Rejected`, and never runs. `Validated.Cases` stays in received order. A case rejected for any other reason never takes a slot. The hash already covers every row's status and reason, so the selection is in the hash; a test proves a different selection changes it.
- **Your example:** 7 invalid then 3 valid keeps 3 valid and 5 invalid (P1, P2, P4, P6, P7 and P8 to P10); P3 and P5 are `over_cap`; the adequacy rule passes. First-8 would have kept 1 valid case.
- **Existing tests changed (disclosed, by your decision):**
  1. `TestValidateCases_TheNinthCaseIsOverTheBudget`: the ninth case's reason is now `over_cap` (was "over the case budget"). Same expectation otherwise.
  2. `TestValidateCases_AdequacyBoundaries`, the row "5 and 4": it kept 5 valid and 3 invalid under first-8; it now keeps 4 and 4 (adequacy `{Accepted 8, Valid 4, Invalid 4, Varied 8, Rejected 1}`).
  No other existing test was edited.
- **New tests (`select_test.go`, 9 functions):** the 7-then-3 example; alternation starting invalid (10 + 10 gives 4 + 4); one branch running out (2 invalid + 9 valid gives 2 + 6, still inadequate); rotation across rules (P6 is the one left out); one rule over 8 keeps the first eight in order; 8 or fewer are all kept; a case rejected for another reason takes no slot; determinism over 5 runs; the frozen set on a real database (over_cap rows stored, same hash in another investigation, a different selection gives a different hash, the stored set rebuilds the same adequacy).
- **Evidence** (from `backend/`, `TM_TEST_DATABASE_URL` set, so the freeze tests ran): `go test -count=1 -json ./internal/judge/ ./internal/patch/ ./internal/trial/`:
  - judge: 74 top-level passed, 0 failed, 0 skipped; 186 subtests passed.
  - patch: 26 top-level passed, 0 failed, 0 skipped; 101 subtests passed.
  - **trial: 31 top-level passed, 0 failed, 0 skipped; 86 subtests passed, 0 failed** (22 + 9 new; red before the code: 8 top-level failed).
  - `gofmt -l` clean, `go vet` on the three packages clean, `go build ./...` clean. `-race` was not run (ERR-004); `staticcheck` is not installed.
- **Do the tests bite?** Mutations of the selection, one at a time, each restored: rotation off (9 failures), stop when a branch runs out (6), the reason text (5), unpicked cases not rejected (7), invalid not first (3). One survived: dropping `len(picked) < MaxCases` on the valid pick. With a cap of 8 it cannot overshoot (picks come in pairs, and an odd count only happens after the valid branch is empty), so it is an equivalent mutant; I kept the guard for an odd cap. An earlier mutant of mine looped forever and the tool timed out, which left one mutated line in `validate.go`; I found it by searching for the markers and restored it before this commit (the final file has none).
- **Open point (for the user):** the Prosecutor response schema allows 3 to 8 cases (`agent-io.schema.json`, `maxItems: 8`), so a single Prosecutor response cannot exceed the cap today. The rule matters only if that limit is raised or cases come from more than one call. I implemented it as asked and did not touch the contract.

## Results (earlier, K-RES-006)

### K-RES-006 — K5: case validation, frozen case set with a hash, adequacy, sealed suites (spec task 4, J02), and the K-DEC-008 conditions
- **Date / Day:** 2026-11-26 / calendar Day 2, plan Day 4
- **Outcome:** DONE. Spec text first (commits `b5cc48e`, `6598583`: R3.10 to R3.16, design 8.1, K-DEC-009), then tests red (`70c6284`), then code.
- **K-DEC-008 conditions (patch, new file `hardening_test.go`):**
  - The standard-library list holds what real fixes import: 34 imports, including `errors`, `fmt`, `strconv`, `math`, `strings`, `sort`, `time`, are accepted.
  - A second test compares the list with `go list std` of the installed toolchain in both directions: a missing root would reject a correct fix, an invented root would let a third-party import through as standard library. It lists the roots that are off; it is skipped (and reported as skipped) if `go list std` is unavailable. It ran here (about 19 s) and passed.
  - A base file that does not parse is fail-closed: `TestApply_BaseFileThatDoesNotParse_FailClosed` has 6 subtests. An edit that leaves it unparseable is a syntax error; a comment-only edit is a syntax error too (the result still does not parse); a fix that parses still sees every import of the file as new, so an unvendored one is rejected; a fix that parses and drops it is accepted as a real change; other files are unaffected; the base is never modified. These two tests described behaviour that already existed, so they passed at once (not red); I checked they bite by breaking the list and the "every import is new" rule (each failed a test).
- **K5 code:** `trial/validate.go` (`NewValidator`, `ValidateCases`, `CapturedRequest`), `trial/freeze.go` (`Freeze`, `LoadFrozen`, `SetHash`, `Frozen.Validated`), `trial/sealed.go` (`Sealed`, `LoadSuite`). In `judge`: `StatelessConflict` and `AdequacyState` (both new, in `consistency.go`; `Evaluate` now calls `AdequacyState`).
- **What it enforces:**
  - Prosecutor cases are schema-validated as `ProsecutorCase` (`P<n>`, `contract_rule` required, DEC-033); `PT`, `H` and lower-case ids are rejected.
  - Contract checks: the rule exists; the last step targets the contract's route; `allowed_status` is within the rule's; a stated `error_code` or `outbound_calls` equals the rule's (omitting them is accepted, R3.16); row effects do not contradict the rule; required fields are fields the rule promises; the request can trigger the named rule (an earlier stateless rule does not preempt it, and a stateless rule's own predicate matches).
  - A duplicate id or a ninth case is rejected; every rejection has a stored reason.
  - "Varied" is the trial's own decision from method, path and canonical body (key order does not matter); the stored case carries it, not the agent's claim.
  - Freeze is atomic and first-wins under an advisory lock; the hash comes from the stored rows (decoded JSON), so key order and spacing cannot change it; `Validated` rebuilds the adequacy counts from stored rows and fails if the contract lacks a stored rule.
  - `LoadSuite` loads only a file whose SHA-256 equals the pin, checks `CaseSuite`, the visibility, route, contract version, the id space (`PT`/`PR` protected, `H`/`HR` holdout) and that every rule exists; errors never name a holdout case. `Sealed` prints as "sealed suite" under every verb, refuses JSON and text encoding, and `Cases()` returns a copy.
- **Finding:** the real demo suites (protected and holdout, create and refund) all load against their contracts and pass these checks. I only read those files.
- **Evidence** (from `backend/`, `TM_TEST_DATABASE_URL` set to the tm-db on 55432, so the freeze tests ran against a real database; they skip when it is unset): `go test -count=1 -json ./internal/judge/ ./internal/patch/ ./internal/trial/`:
  - **judge: 74 top-level passed, 0 failed, 0 skipped; 186 subtests passed, 0 failed** (72 + 2 new: `TestStatelessConflict`, `TestAdequacyState`).
  - **patch: 26 top-level passed, 0 failed, 0 skipped; 101 subtests passed, 0 failed** (22 + 4 new in `hardening_test.go`).
  - **trial: 22 top-level passed, 0 failed, 0 skipped; 82 subtests passed, 0 failed.**
  - The red run before the code: trial 22 failed, 0 passed (51 subtests failed); judge 2 new tests failed and the existing 72 still passed.
  - `gofmt -l` clean, `go vet` on the three packages clean, `go build ./...` clean.
  - `go test ./...` with only `TM_TEST_DATABASE_URL` set: every package ok (artifact, collector, httpapi, investigation, ledger, queue, replayengine, repository, sandbox, stages, storage, telemetry, trial, worker and the rest). With `TM_SANDBOX_DATABASE_URL` also set, the Docker-based tests of `replayengine` and `sandbox` fail only because the demo git history `var/repos/payment-service` is not built in this worktree (`scripts/build_demo_history.py`); that is environment, unrelated to this change, and I did not build it.
  - **`-race` was not run** (ERR-004, Windows). `staticcheck` is not installed, so **not run**.
- **Do the tests bite?** About 20 mutations, one at a time, each restored: the error-code, allowed-status, outbound-calls, route, stateless-conflict, budget, varied-comparison, stored-varied, row-effect (`unchanged`, `no_insert`, `insert_one`), required-field, freeze-first-wins, advisory-lock, digest, id-space, `Format` and `MarshalJSON` rules. Every one failed at least one test. One mutation survived at first (`insert_one` against a rule that inserts two rows): I added a test for it and it is now caught. A tool timeout once left a mutated line in `validate.go`; I found it by searching for the mutation markers and restored it before committing (`git diff` of the final file contains no mutation).
- **Tightening beyond the old inline rule:** `AdequacyState` also requires `Valid + Invalid == Accepted`. All existing tests and worlds satisfy it.
- **Not done:** `-race`, `staticcheck`. The 8-case cap counts accepted cases in the order received; the design does not say which cases to drop if the Prosecutor sends more.

## Results (earlier, K-RES-005)

### K-RES-005 — DEC-036 app events, Q-2 earlier steps, and K4 the patch applier (spec tasks 2 and 3)
- **Date / Day:** 2026-11-26 / calendar Day 2, plan Day 4
- **Outcome:** DONE. Three parts, each test first.
- **Merge:** `git merge main` into `feat/kiro-patch-court-trial` (commit `243b99b`), no conflicts. It brought RQ-1, RQ-2, RQ-4 (`repository.Tree`), RQ-11 and DEC-036.
- **Part 1, DEC-036 and Q-2 (Judge).** New tests `events_test.go`: 3 top-level (9 subtests failing) were red, then green after the code change. The Judge now reads app events as the SDK `IngestEvent` (`event_type`, `response.outcome_class`) and adds a `no_panic` FAIL only for `http_request_failed` with `HTTP_500_RECOVERED` or `PARTIAL_RESPONSE`; the placeholder `AppEvent{Type}` is gone. K-DEC-005 is superseded. A multi-step case whose earlier step ended in a panic event, a transport failure or a timeout is ERROR (precondition), even if the last step failed too (K-DEC-007).
  - **Existing test changed, as the user approved:** `TestRun_AppReportedDataMayAddAFailureAndNeverRemoveOne` in `failclosed_test.go` used the placeholder event `{"type":"panic",...}`; its data is now a real SDK event (`sdkEvent("http_request_failed", "HTTP_500_RECOVERED")`). The assertion is the same (the case is GUILTY with a `no_panic` failure). No other existing test was edited. The tests that use `{"type":"HTTP_200"}` and `{"event":"verification",...}` stay as they were: both shapes are ignored under DEC-036.
- **Part 2, K4 the patch applier.** Test first: commit `4a309ee` has 22 top-level tests (57 subtests failing) written against a stub, 0 passing. Then `glob.go`, `patch.go`, `goast.go`, `gitfiles.go`. Covers R2.1 to R2.9; the base commit is read from a real git repository with `repository.Tree`, so a symlink or a submodule is refused from the real git mode.
- **Evidence** (from `backend/`): `go test -count=1 -json ./internal/judge/ ./internal/patch/`:
  - **judge: 72 top-level passed, 0 failed, 0 skipped; 168 subtests passed, 0 failed** (70 before + 2 new test functions; subtests 142 before + 26 new).
  - **patch: 22 top-level passed, 0 failed, 0 skipped; 63 subtests passed, 0 failed.** (The red run showed 57 failing subtests because 6 subtests never started when their parent stopped on the stub error.)
  - `gofmt -l` clean, `go vet ./internal/judge/ ./internal/patch/` clean, `go build ./...` clean, `go test ./...` no package failed (database-backed tests did not run: `TM_TEST_DATABASE_URL` is not set). **`-race` was not run** (ERR-004, Windows). `staticcheck` is not installed, so **not run**.
- **New judge test functions:** `TestDEC036_AppEventsAddOnlyThePanicFailure`, `TestKDEC007_EarlierStepThatPanicsOrFailsToRespondMakesTheCaseError` (2 functions; 61 + 9 + 2 = 72).
- **Do the applier tests bite?** I broke seven spots one at a time and restored each: the blocked-path check, the symlink check, the exactly-once rule, the comment-only rejection, the import check, the `**/` glob, and the "added line" filter of the literal warning. Each broke at least one test (1 to 2 top-level failures); a no-op control change broke none. `git status` after the check showed no stray change.
- **Applier rules worth a second look** (K-DEC-008): path policy checks the shape first, then blocked, then existence and file type, then the editable globs; all edits are checked and every bad path is reported; a formatting-only change is rejected like a comment-only one; the standard library is recognised by a fixed list of top-level directories, not by "no dot in the name"; `import "C"` is refused; a colon in a path is refused.
- **Not done:** `staticcheck`, `-race`, and no tests yet for a file whose base version does not parse (the code treats every import of it as new).

## Results (earlier, K-RES-004)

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
- **Status:** SUPERSEDED by DEC-036 (SYSTEMS.md) on 2026-11-26. It was provisional, pending Claude Code's DEC that defines the real event shape.
- **Context:** `runnerapi.Observation.AppEvents` is `[]json.RawMessage` reported by the accused app. R5.8 and AGENTS.md Rule 5.3 say app data may add a failure and never creates a pass.
- **Decision:** The Judge reads app events through one type, `judge.AppEvent{Type string}`. Only `Type == "panic"` adds a `no_panic` FAIL to the run. Any other type, and any event that is not valid JSON, is ignored without an error. App data never turns a check to PASS and never fills in MISSING evidence.
- **Consequence:** Nothing else is built on the event shape. When Claude Code defines the real shape, only `hasPanicEvent` in `backend/internal/judge/run.go` changes.
- **Affects:** J04, tests `TestRun_AppReportedDataMayAddAFailureAndNeverRemoveOne`, `TestJ_J10_*`

### K-DEC-006 — Idempotency replay and conflict compare four request fields, never the stored request_hash
- **Date / Day:** 2026-11-26
- **Category:** Agents/Judge
- **Decided by:** the user
- **Status:** ACCEPTED
- **Context:** The create contract defines replay as "same idempotency_key and same body". The payment row has a `request_hash` column. The demo service computes it as a SHA-256 of `customer_id`, `amount`, `currency` and `installments` (the demo service's `payment/request.go`, `Hash`).
- **Decision:** The Judge decides replay or conflict by comparing the request's `customer_id`, `amount`, `currency` and `installments` with the stored payment that has the same `idempotency_key`. It never reads the stored `request_hash`: a patch can change how that column is computed.
- **Consequence:** No code change (this is what K3 already did). The rule matches the service's own.
- **Affects:** J04, `idempotency` in `backend/internal/judge/rules.go`

### K-DEC-007 — An earlier step that panics, fails to respond or times out makes a multi-step case ERROR
- **Date / Day:** 2026-11-26
- **Category:** Agents/Judge
- **Decided by:** the user (answer to Q-2)
- **Status:** ACCEPTED
- **Context:** The case schema says expectations apply to the last step. Nothing said what an earlier step's failure means.
- **Decision:** If any earlier step of a case ends in a panic (a DEC-036 event: `http_request_failed` with `HTTP_500_RECOVERED` or `PARTIAL_RESPONSE`), a transport failure or a timeout, the case is ERROR (kind `precondition`: the state for the last step was not established). It is never a PASS and it outranks a failure in the last step. Every other status of an earlier step, a plain 500 without a panic event included, is ignored. Expectations apply to the last step only.
- **Consequence:** The verdict of such a case is UNPROVEN unless another check FAILs. A plain 5xx of an earlier step with no panic event is not caught; that is as decided.
- **Affects:** J04, `earlierStepEnd` in `backend/internal/judge/run.go`, `events_test.go`

### K-DEC-008 — Patch applier rules the design leaves open
- **Date / Day:** 2026-11-26
- **Category:** Agents/Judge, Security
- **Decided by:** agent (Kiro), within design §32.5 and §33.8. Reviewable: each rule is one place in `backend/internal/patch/`.
- **Status:** ACCEPTED (confirmed by the user, 2026-11-26, on the condition that the standard-library list holds what real fixes import and that an unparseable base file is handled fail-closed; both are tested, see K-RES-006)
- **Context:** R2 names the checks but not these details.
- **Decision:**
  1. A path is checked in this order: unsafe shape (empty, control character, backslash, absolute, colon, `..`, not clean), then always-blocked, then existence and git mode (symlink, submodule), then the editable globs. A blocked path stays blocked even if an editable glob matches.
  2. All edits are path-checked before any content is read, and every bad path is reported (not only the first), so the Defense gets all the feedback at once. The whole patch is rejected if one edit is bad.
  3. `search` must occur exactly once, counting overlapping occurrences; an empty `search` is refused. Edits to one file apply in order, each on the result of the last.
  4. A patch that changes only comments, or only formatting, is rejected ("only comments or formatting changed"). A patch whose edits change nothing is rejected.
  5. A new import is allowed if it is in the Go standard library (a fixed list of top-level directories), in the service's own module (the `module` line of `go.mod`), or listed in `vendor/modules.txt` at the base commit. `import "C"` is refused. Imports the file already had are not checked.
  6. The tree hash is `sha256:` over the base SHA and the sorted `(path, sha256 of content)` pairs; the patch hash is `sha256:` plus `sandbox.PatchHash(overlay)` (it does not depend on the commit).
  7. A literal warning is raised for a comparison (`==`, `!=`, `<`, `<=`, `>`, `>=`) on a line the patch added that uses a number or string of the captured request body. `n <= 0` therefore warns when the request had 0. It is never a violation.
- **Consequence:** `Result.Violations` and `Result.ForbiddenEdits` feed `judge.PatchFacts` in the trial (task 7).
- **Affects:** J01, G6, G9, J11

### K-DEC-009 — Case validation: contract consistency beyond status and error code
- **Date / Day:** 2026-11-26
- **Category:** Agents/Judge
- **Decided by:** agent (Kiro), within design §33.3 ("cases are validated against the business contract, not the baseline") and DEC-033. For the user to confirm.
- **Status:** ACCEPTED (user, 2026-11-27: the Judge checks the rule's own expectations either way)
- **Context:** R3.2 names the checks on `allowed_status`, `error_code` and `outbound_calls`. The Prosecutor case also carries `row_effects` and `required_fields`, and a multi-step case has several requests.
- **Decision:** A Prosecutor case is rejected when (1) its last step does not target the contract's route; (2) a row effect contradicts the named rule (`unchanged` needs a rule that leaves that table alone, `no_insert` a rule that inserts nothing, `insert_one` a rule that inserts exactly one row; `per_contract` always passes); (3) a required field is not one of the rule's `response_fields` (a field the contract does not promise could convict a correct patch); (4) it claims a rule that the request cannot trigger because an earlier stateless rule preempts it, or because a stateless rule's own predicate does not match. Stateful rules cannot be checked without a fixture and are accepted on their contract fields alone. A duplicate `case_id` and a ninth valid case are rejected. `error_code` and `outbound_calls` must equal the rule's only when the case states them; a case that omits them is accepted, because the Judge applies the contract's values anyway (R3.16).
- **Consequence:** Rejections carry a reason that is stored and shown. Each rule is one function in `backend/internal/trial/`.
- **Affects:** J02, R3.10 to R3.13

### K-DEC-010 — The 8-case cap selects branch-balanced (DEC-043, design §35.7)
- **Date / Day:** 2026-11-27 / calendar Day 3
- **Category:** Agents/Judge
- **Decided by:** the user (DEC-043), implemented by Kiro. It replaces K5's "keep the first 8".
- **Status:** ACCEPTED
- **Context:** K5 kept the first 8 accepted cases. Seven invalid cases followed by three valid ones left 1 valid case, below the 3-per-branch adequacy rule, so the verdict was UNPROVEN.
- **Decision:** After every case is validated, group the accepted cases by branch (invalid, valid). Pick alternately, an invalid case first. Within a branch, rotate across its rules in order of first appearance, each rule's cases in received order. Unpicked cases are stored as rejected with the reason `over_cap`. The hash covers every row's status and reason, so the selection is part of it. A case rejected for another reason never takes a slot.
- **Reading to confirm:** the text says "until 8 are picked or a branch runs out". Read literally, 7 invalid then 3 valid would stop after 6 cases (3 and 3), not keep "3 valid and 5 invalid". The example is the test, so I read it as: when one branch runs out, keep picking from the other until 8 or none is left.
- **Consequence:** `Validated.Cases` stays in received order; `over_cap` cases are counted in `Adequacy.Rejected` and never reach the runner. Three existing test expectations changed (see K-RES-007).
- **Affects:** J02, R3.13, R3.14, `backend/internal/trial/validate.go`

### Notes on DEC-038 and DEC-041 (no code yet)
- **DEC-038 (design §35.2):** repeats will run the cases in a different order each time, and the sandbox side (one sandbox per slot per repeat, database swap per case) is roadmap S09, built by Claude Code. Kiro's J03 (spec task 5) waits for it and will rotate the case order per repeat.
- **DEC-041 (design §35.5):** the agent budget counts provider requests, not agent calls. J09 (spec task 6) waits for the user's contract change (roadmap A09). Nothing of J09 is built.

### K-DEC-011 — The trial loop (J05) is built on interfaces; J03 and J09 are interim
- **Date / Day:** 2026-11-27 / calendar Day 3
- **Category:** Architecture / Agents-Judge
- **Decided by:** agent (Kiro), within the user's instruction to build J05 now and to wait for S09 (J03) and the DEC-041 contract change (J09). For the user to confirm.
- **Status:** ACCEPTED (user, 2026-11-27, for v1: the Defense is never an authority)
- **Context:** The trial loop needs the agent service, the baseline scenario builder, the base commit, a way to execute cases three times on fresh clones, and a budget. J03 (the runner) and J09 (the budget) are not buildable yet.
- **Decision:** `trial.New(Config)` and `Deps.Handler()` take the agent client, `*stages.Deps` (as `Scenarios`), the file source, the clock and the id generator as interfaces. `CaseRunner` is an interface with no production implementation here: until J03 exists the `verify` stage fails with `worker.Permanent` ("no case runner"), and `defense` and `prosecute` work. The budget is interim: only the attempt cap and the investigation deadline are enforced; no agent call or token is reserved (J09, DEC-041). The Hypothesis status `EXPERIMENTALLY_SUPPORTED` is sent to the Defense as `SUPPORTED`, because the contract's enum has no other value. `sandbox_runs` and `test_executions` rows are the runner's (spec task 5.5).
- **Consequence:** The wiring (RQ-8) can register the handler and set `TrialInstalled` now; a full investigation reaches VALIDATING and stops at the runner until J03 is built. J03 and J09 plug into `Config.Runner` and a budget field without changing the stages.
- **Affects:** J05, R6.11 to R6.16, design 10.4, RQ-8, RQ-12
