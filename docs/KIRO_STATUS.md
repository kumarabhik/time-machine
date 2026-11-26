# Kiro status

Kiro's own tracking file (owned by Kiro; see [WORK_SPLIT.md](WORK_SPLIT.md)). Kiro does not edit ROADMAP.md, SYSTEMS.md or WHAT_AM_I_DOING_NOW.md. Claude Code copies these entries into SYSTEMS.md when it merges Kiro's branch.
Append only. Use the templates in SYSTEMS.md, with `K-` IDs.

## Now

- Step: K1 written, waiting for the user's review (2026-11-26). The spec `patch-court-trial` is in `.kiro/specs/patch-court-trial/` (requirements.md, design.md, tasks.md). No code exists yet.
- Next: K2, task 1 of the spec (golden tests G1 to G10 and the v1 J-tests, failing first), after the user confirms assumptions A-1 to A-5.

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

## Results (K-RES-###)

### K-RES-001 — F03 spec `patch-court-trial` drafted
- **Date / Day:** 2026-11-26 / calendar Day 2, plan Day 4
- **Outcome:** DONE (spec files only; no code, no tests run)
- **Evidence:** `.kiro/specs/patch-court-trial/requirements.md` (9 requirements; Requirement 1 has 14 fail-closed rules FC-01 to FC-14 and a traceability table of G1 to G10 and J01 to J25 [v1]), `design.md` (13 sections), `tasks.md` (7 tasks in the order X01, J04, J01, J02, J03, J09, J05).
- **Notes:** How the files were made is recorded in `docs/KIRO_LOG.md`: the Kiro agent wrote them in chat, and `/spec new` was not run. ROADMAP F03 should not be ticked until the user decides whether that is acceptable.

## Errors (K-ERR-###)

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
