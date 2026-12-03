# Claude Code status (DEC-066)

Claude Code's results, errors and decisions while it works in `../time-machine-claude` on `feat/claude-v1`. Same templates as [SYSTEMS.md](../SYSTEMS.md), with `CC-RES-###`, `CC-ERR-###` and `CC-DEC-###` IDs. Kiro copies these into SYSTEMS.md when it merges (DEC-053). Tasks: [CLAUDE_TASKS.md](CLAUDE_TASKS.md).

## Session 1 (2026-12-01)

**Rule 0 read:** AGENTS.md, CLAUDE.md, docs/CLAUDE_TASKS.md, WHAT_AM_I_DOING_NOW.md, ROADMAP.md, PLAN_10_DAYS.md, docs/WORK_SPLIT.md, docs/KIRO_LOG.md and README.md in full. SYSTEMS.md: the log rules and templates, the baseline PD table, RES-066 to RES-098, DEC-061 to DEC-066 and the ERR-047 entry. Design doc: §32.10, §32.11, §33.19 (the J rows), §33.23, §35.4, §35.5. **Not read in full:** the rest of SYSTEMS.md and of the design doc, the other docs (`KIRO_STATUS.md`, `CODEX_STATUS.md`, `CODEX_TASKS.md`, `KIRO_TASKS.md`, `EDGE_CASE_AUDIT.md`, the review, the specs, the steering files, the agent prompts). These tasks change only docs and the evaluation harness.

Day 7 of 10 (calendar Dec 1), phase v1, gate G4 next (Dec 2 evening IST).

---

## Results

### CC-RES-001 - X07 measured evaluation: harness, golden and system numbers, docs/EVALUATION.md (CC1)
- **Date / Day:** 2026-12-01 / Day 7
- **Outcome:** MEASURED. X07 can be ticked by Kiro after review.
- **Built:**
  - `scripts/eval/stats.py`: exact two-sided Clopper-Pearson interval (standard library, bisection on the binomial CDF), `rate()` prints "k of n (x%, 95% CI lo% to hi%)", `timing()` prints n, median, min, max and never p95.
  - `scripts/eval/golden_eval.py`: runs `go test -count=1 -json -run '^(TestGolden_|TestJ_)' ./internal/judge/`, classifies all 41 leaf tests (23 bad, 5 good with J14 a duplicate of G1, 13 evidence missing), reads each leaf's real outcome. A failing leaf's verdict comes from its own `verdict = "X"` message or is UNKNOWN (never counted as caught); a missing or skipped leaf is reported missing; an unclassified golden test stops the report (exit 2). No golden expectation was changed (Rule 7.2).
  - `scripts/eval/system_eval.py`: read-only `psql` through `docker exec time-machine-tm-db-1`: the 12 patch attempts of the 7 live runs, reproduction counts, attempt timings.
  - `scripts/eval/run_eval.sh`: one command for all three.
  - `tests/eval/test_eval_harness.py`: 15 tests. The design §35.4 interval table (0 of 7, 10, 15) and its n = 36 claim, a known interior value (5 of 10: 0.187086 to 0.812914), bad inputs refused, a failing leaf with and without a verdict, a missing and a skipped leaf, an unclassified test, exit codes 0, 1, 2 and no numbers on a harness error.
  - `docs/EVALUATION.md`; README "Measured evaluation" now summarises and links it.
- **Commands and counts:**
  - `python -I -m unittest discover -s tests/eval`: **Ran 15 tests, OK.**
  - `uvx ruff check scripts/eval tests/eval`: All checks passed. `uvx ruff format --check`: clean.
  - `bash scripts/eval/run_eval.sh`: exit 0. Golden: **41 leaf tests passed, 0 failed** (go test 25.8 s). Catch rate **22 of 23** (95% CI 78.1% to 99.9%); false validation **0 of 23** (0% to 14.8%); false conviction **0 of 4** (0% to 60.2%); good PROVEN 3 of 4 (J25 MITIGATED by design); broken evidence accepted 0 of 13 (0% to 24.7%).
  - Live (case reports, no rate; at most 3 runs share a setup): 12 attempts, 9 judged (7 GUILTY, 1 UNPROVEN, 1 PROVEN), 3 not judged.
  - Reproduction: G3 counted pass **12 of 12** (73.5% to 100%); all stored **81 of 83** (91.6% to 99.7%); the 2 misses are ERR-047 (refund before route setup).
  - Timing: verified REPLAY attempt n = 14, median 110.4 s (min 105.3, max 190.4); LIVE attempt n = 5, median 169.0 s; whole REPLAY trial n = 7, median 348.8 s; reproduce only n = 9, median 9.0 s.
- **Not used:** `sandbox_runs.started_at/completed_at`. For the CANDIDATE runs of one patch they span 8.6 to 147.3 s, which contradicts the verify durations in RES-089 (3 min 43 s) and RES-095; the attempt time is measured from `patches.created_at` to `verdicts.issued_at` instead. See the request below.
- **No live LLM call was made.**

### CC-RES-002 - L06 README for judges and the draft submission (CC2)
- **Date / Day:** 2026-12-01 / Day 7
- **Outcome:** DONE (draft). L06 stays open for the user's items (video link, public repo, hosted demo, the rules re-read) and the final version on Day 10.
- **README.md** rewritten for a judge: the pitch and the demo story (live RES-095) first; a real verdict screenshot labelled as live run RES-089; the keyless demo steps (build demo history, images, fixture template, `docker compose up`, `bash tests/deploy/g3_demo.sh 1`) with the expected output copied from `g3_demo.sh`'s print format and RES-096; the measured results from CC-RES-001; honest limits (synthetic data, replay vs live, APPROXIMATE fidelity, small samples, the 63.2% repeat limit, the Groq free tier, Docker isolation, x86 only); "what works" with the command or RES behind each row. The old "Not yet: an end-to-end trial" text is gone (G3 passed, RES-096). The fresh-checkout line says "not yet verified" until CC3.
- **docs/SUBMISSION.md** (new): pitch, what it does, measured results, how it was built (three agents and their paths, by DEC), **How Kiro was used** built only from dated KIRO_LOG entries, with what the log says was *not* done: `/spec new` not run and 3 of 4 core specs not generated (F03); hooks and steering written by Claude Code outside Kiro, then observed firing or loaded; the DEC-059 hook bypass; MCP not claimed (Context7 configured, no logged call; `mcp/` not registered in Kiro). Pre-existing components from `go.mod`, `agents/pyproject.toml`, `frontend/package.json`, `mcp/package.json`, `warden/CMakeLists.txt`. A `[USER]` checklist.
- **Checked against the source, not memory:** `git log --all --grep='^Kiro-Spec:'`: 27 commits, all `patch-court-trial/<task>`. v2 prompts first added 2026-11-28 10:30 UTC, after RES-074 (05:53 UTC), so RES-074 ran v1. DEC-059's text. KIRO_LOG's three "spec after code" notes. Unmeasured claims removed before commit (a disk-size figure; "about 6 minutes" became RES-096's 5.5).
- **Not done:** no screenshot was retaken; the README image is an existing one from `docs/screenshots/g3/`.

### CC-RES-003 - L03 fresh x86 install, documented (CC3)
- **Date / Day:** 2026-12-01 / Day 7, 13:53:33 to 14:01:33 UTC
- **Outcome:** DONE for x86-64. L03 stays `[~]`: ARM needs an ARM machine from the user, and it is not claimed.
- **Machine:** AMD Ryzen 7 4800H, Windows 11 Home, Docker Desktop 29.2.1 (WSL2 kernel 6.18.58.1), Go 1.26.3, Python 3.11.9, uv 0.11.2.
- **Starting state:** a clean worktree of `main` at `3fb8af6` (plus docs-only commits), with **no `var/` and no `.env`**. The main stack (`time-machine-*`) kept running and was not touched. No `tm-fresh` volumes existed, and port 28080 was free.
- **Steps and results, in order (the README's fresh-machine steps):**
  1. `uv run --no-project python -I scripts/build_demo_history.py --verify`: c0 to c3 verify ok, SHAs `08aef5c`, `f7f87e9`, `13503dd`, `6416d3f` (the same as documented, so the build is deterministic), 1 min 15 s.
  2. `bash scripts/build_images.sh`: `OK: tm-runner:latest tm-runtime:latest tm-warden:latest`, 25 s. These tags are shared with the main stack; they were rebuilt from source identical to `main` (`git log main..feat/claude-v1` touches docs and `scripts/eval` only).
  3. `bash tests/deploy/fresh_install.sh` (project `tm-fresh`, its own volumes, API on 28080; it runs `docker compose up --build --wait` for the databases, `scripts/build_fixture_template.sh`, then api, worker, docker-proxy and agents): **exit 0, real 8 m 0.5 s.**
     - e2e_reproduce: `inv_b31caea5375c4a66` COMPLETED MATCHED APPROXIMATE.
     - `g3_demo.sh 1`: zero_installments, missing_customer and fake_fix_refund each COMPLETED MATCHED APPROXIMATE; missing_context WAITING_FOR_CONTEXT NOT_ATTEMPTED FORENSIC; refund trial `inv_aa2040f25cf6e9dc` `verdicts ['GUILTY', 'PROVEN'] | agent messages 4 | not REPLAY []`; **G3: 1 of 1 runs passed**.
     - `agent calls: 4, recording misses: 0`; `containers left: 0`. Afterwards no `tm-fresh` volume and no `tm.owner=fresh` container remained (checked).
- **Not covered by this run:** the `frontend` container (the fresh override has no UI port, and the script never starts it), and a machine without the base images (`postgres:16-alpine`, Go, Python and Node build images were already in the local Docker cache, so nothing was downloaded from scratch). No live LLM call was made.
- **README:** the "Run the demo" section now states this verification and its limits.


## Session 2 (2026-12-01 to 2026-12-02): bonus CB1, GitHub integration (DEC-068)

Branch `feat/claude-bonus` from `main` at `2d3a347` (`auth.Can` on main). Read for this task: docs/CLAUDE_TASKS.md "Bonus features (DEC-068)", SYSTEMS.md DEC-067 and DEC-068, design §15, §18.1, §18.2, FR16, and the auth, httpapi, deployment, ledger, patch, trial and manifest code it builds on.

### CC-RES-004 - CB1 GitHub integration: P2-15 verified webhooks and P2-04 human-approved pull requests, dry run by default
- **Date / Day:** 2026-12-02 / Day 8
- **Outcome:** DONE on `feat/claude-bonus`, for Kiro's review (DEC-053, DEC-057). **No real pull request was created or attempted; no request reached github.com.**
- **Built (new files unless noted):**
  - Contract (`contracts/openapi.yaml`, new paths and schemas only): `POST /webhooks/github` (`security: []`, header bounds, 200/202/400/401/413/415/503), `POST /patches/{patchId}/pull-request` (`PatchId` 1 to 128 characters; 200/400/403/404/409/502), `WebhookResult`, `PullRequestRequest` (`dry_run`, default true, no other field), `PullRequestPlan`. Regenerated with `gen-contracts.sh`.
  - Migration `0007_github.sql`: `github_deliveries` (verified deliveries only), `pull_requests` (at most one SENDING or SENT per patch; `dry_run = (status = 'DRY_RUN')`).
  - `backend/internal/github`: `signature.go` (constant-time HMAC-SHA256; an empty secret verifies nothing), `webhook.go` (handler; push and deployment_status), `pullrequest.go` (service), `client.go` (GitHub REST git data and pulls; used only for a real send).
  - `backend/internal/httpapi/pullrequest.go` (handler), `backend/cmd/api/github.go` (configuration checks, `mountWebhook`).
  - `frontend/src/features/pull-request/` (`PullRequestPanel.tsx`, `pullRequestApi.ts`, tests).
  - `docs/GITHUB_INTEGRATION.md`.
- **Existing files changed (for your approval, request 5):** `backend/internal/httpapi/server.go` (one field `PullRequests`), `backend/cmd/api/main.go` (reads the config, builds the service, mounts the webhook), `frontend/src/features/verdict/VerdictPage.tsx` (one import and one `<PullRequestPanel>` line; Codex's file), and the generated `api.gen.go`, `unimplemented.gen.go`, `schema.d.ts`.
- **Tests, red first** (compile failures seen before the code) for the webhook handler, the PR service and the config. The signature check was written together with its test, not red first.
  - `go test ./internal/github/`: ok.
    - Signature: 13 cases, including GitHub's documented example.
    - Webhook refusals store nothing (10 cases): missing, wrong, other-body and malformed signature; form encoding (415); no event or delivery header; a 129-character delivery ID; signed non-JSON; a short sha. No secret: 503.
    - Body limit: exactly 256 KB accepted; 256 KB + 1 refused with 413, with and without Content-Length.
    - Unknown events: 202 IGNORED. Push: 2 commits recorded, no guessed parent; a re-push records 0. Unregistered repository: 202.
    - **Replay of the same delivery, and the same delivery ID with another validly signed body: 200 DUPLICATE, commits stay at 1.** 12 concurrent copies: exactly 1 PROCESSED, 11 DUPLICATE.
    - deployment_status: success registers; the repository's only service is used when none is named; pending, failure, an unknown environment and a service on another repository are 202 IGNORED with a reason; a conflicting redeployment is 409 and its delivery is not kept; a bad sha is 400.
    - PR permission table: no principal, viewer (even with the flag), developer and admin without the grant, guest with role admin and the flag, ingest with the flag are all refused and nothing is written; developer and admin with the grant are allowed.
    - Dry-run plan: branch, base, the patched file's full content and sha256, tree hash equal to the stored one, a body with the verdict, scope, every hash, "Not deployed to production" and "never merges"; an audit event, a ledger entry with the body digest and a DRY_RUN row; a second request gives the same body.
    - Refusals that write nothing: unknown patch, another project's patch, a GUILTY patch, a patch without a verdict, PROVEN without a certificate, a tampered tree hash, a real send without configuration.
    - Fake GitHub only: a dry run with GitHub configured makes **0** requests; a real send makes exactly the 6 calls in order and sends the patched content; a second real send is refused; a fake 422 is recorded FAILED and a later retry is allowed.
  - `go test ./cmd/api/`: ok (config: 2 good settings, 13 bad ones incl. a 15-character secret, half a configuration, path traversal, an owner over 39 characters; routing of the webhook path).
  - `go test -run CreatePullRequest ./internal/httpapi/`: ok (401 with no token and with the ingest token; 403 for the bootstrap admin; 422 for a wrong type and an unknown field; 400 for malformed JSON and a 129-character patch id; no audit rows; 501 when not wired; 404 with a granted principal).
  - **Mutation check:** removing the `auth.Can` check, the tree-hash comparison or the signature check each made its test fail (3 of 3 caught); restored.
  - Full backend with both databases and `DOCKER_BUILDKIT=0`, `-timeout 60m`: **35 packages ok, 1 failed** (`replayengine` `TestTwoSlotsBuildANewCandidateImageOnce`: its own 10-minute build deadline under full-suite load, CC-ERR-001). Alone: that test ok (58 s); the whole `replayengine` package **39 passed, 1 skipped, 0 failed**.
  - `gofmt -l` clean, `go vet` clean on the changed packages. `staticcheck` and `-race` not run (not installed, ERR-004).
  - Frontend: `npm run typecheck` clean; `npm run lint` clean (0 warnings, after moving the helpers out of the component file); `npx vitest run` **14 files, 120 passed, 0 failed** (main had 111; 9 new).
  - Contracts: `bash scripts/gen-contracts.sh` **103 passed, 0 failed**.
- **The demo 3 times on an isolated stack built from this branch:** **G3: 3 of 3 runs passed**, clean (`FRESH_RUNS=3 bash tests/deploy/fresh_install.sh`, project tm-fresh on new volumes, so migration 0007 and the new API ran from scratch; nothing else used that stack; exit 0, 20 min 57 s, 2026-12-02 03:09 to 03:31 UTC). Each run: zero_installments, missing_customer, fake_fix_refund COMPLETED MATCHED APPROXIMATE, missing_context WAITING_FOR_CONTEXT; refund trials `inv_a94c0458d2e5dbe4`, `inv_57160e80c85fee99`, `inv_ab33cc259d6ac113` each verdicts GUILTY then PROVEN, 4 agent messages, all REPLAY. Agent calls 12, recording misses 0, containers left 0, no tm-fresh volume or container left. Smoke test on an earlier tm-fresh stack of this branch: POST /webhooks/github 503 WEBHOOK_NOT_CONFIGURED (no secret set), POST /patches/pat_x/pull-request 403 FORBIDDEN for the dev admin (no grant), /healthz 200. **Correction:** commit `243a705` reported an earlier 3 of 3 whose run 3 was contaminated (CC-ERR-003); this clean pass replaces it.

## Session 3 (2026-12-02): bonus CB2, Git bisect (P2-03, design §24.1)

`feat/claude-bonus` fast-forwarded to main `e9dbdd3` (CB1 merged as `51ee330`, fair queue, access control). Read for this task: docs/CLAUDE_TASKS.md CB2, WHAT_AM_I_DOING_NOW, design §24.1 and §33.16, and the counterfactual stage (J07), replay engine, queue, worker, permission table and branches contract it builds on.

### CC-RES-005 - CB2 Git bisect replay and bisect view (P2-03, §24.1)
- **Date / Day:** 2026-12-02 / Day 8
- **Outcome:** DONE on `feat/claude-bonus`, for Kiro's review (DEC-053, DEC-057). Replay only; no LLM call.
- **Built (new files unless noted):**
  - Contract (`contracts/openapi.yaml`, new path and schemas only): `POST /investigations/{id}/bisect` (202; 400/403/404/409/422), `GET` (200/404); `StartBisectRequest` (`good_commit` 40-hex, `repeats` 1 to 3, default 2, no other field), `Bisect`, `BisectStep`. Regenerated with `gen-contracts.sh`.
  - Migration `0009_bisect.sql`: `bisects` (at most one non-FAILED per investigation) and `bisect_steps` (one row per commit, with the job ID and fencing token that wrote it).
  - `backend/internal/bisect`: `search.go` (pure search), `range.go` (first-parent range, migration check), `service.go` (start and read), `runner.go` (the `bisect` job, one per step), `engine.go` (replay through the stages' pinned scenario).
  - `backend/internal/httpapi/bisect.go`; `frontend/src/features/bisect/` (panel on the counterfactual page); `docs/BISECT.md`.
- **Existing files changed (for your approval, request 13):** `httpapi/permission.go` (two rows), `httpapi/server.go` (one field), `cmd/worker/main.go` and `cmd/api/main.go` (one line each), Codex's `CounterfactualPage.tsx` (one import, one line), the regenerated clients; new test file `internal/stages/bisect_integration_test.go`.
- **Tests, red first** (a compile failure before the code for the search, range, service, runner and panel; a real failing assertion for the permanent-failure and restart cases):
  - `go test ./internal/bisect/` with PostgreSQL: **ok**.
    - Search: the walk-through table (12 cases), a good commit that does not pass (4 outcomes), the step limit, 10 refused inputs, every boundary of a 256-commit range found within 9 steps, and 2,000 seeded random histories with skips (FOUND always names the true first failing commit; INCONCLUSIVE always lists it).
    - Range: first-parent order, a merge (side commit excluded and refused as good), 7 refusals, the 256-commit limit and 257 refused (skipped with `-short`), the migration digest.
    - Start: queues step 1; the J07 default; 12 refusals that write nothing (no good commit, unknown, other project, ANALYZING, CANCELLING, MISMATCHED, AMBIGUOUS, incident commit as good, unknown and malformed good, repeats -1 and 4); a good commit with other migrations; repeats 0, 1 and 3; **8 concurrent starts give exactly 1 bisect and 1 job**; reads scoped to the project.
    - Step job (fake replayer, real git): FOUND with 2 runs per step, evidence hashes, 1 ledger entry, 1 event, investigation unchanged (status and version); a build failure plus a flaky commit leave 3 candidates; a commit with other migrations is never replayed; another failure is skipped; a failing good commit ends without a boundary; an incomplete replay is not a PASS; 3 infrastructure failures end FAILED and a restart works while a second running one is refused; a permanent failure ends FAILED on attempt 1; a stale duplicate job writes nothing; bad payloads refused; the step limit.
  - **Demo history on real sandboxes** (`go test -run TestBisectFindsTheCommitThatIntroducedTheDefect ./internal/stages/`): zero-installments reproduced on c3, bisected from c0, 2 repeats: c0 PASS (HTTP_422 twice), c1 FAIL (MATCHED twice): **FOUND, first failing c1, last passing c0**, 56 s.
  - `go test -run Bisect ./internal/httpapi/`: 4 passed (401 no token and ingest; 403 viewer start; 422 for repeats 0, -1, 4, 1.5, a short SHA and an unknown field; 400 malformed; 404 unknown; 409 INVESTIGATION_ACTIVE and BASELINE_NOT_MATCHED; 422 GOOD_COMMIT_REQUIRED and GOOD_COMMIT_NOT_ON_HISTORY twice; refusals write nothing; 202 with repeats 3; 409 BISECT_EXISTS; viewer reads 200; 501 when not wired; a guest refused NOT_YOUR_INVESTIGATION).
  - **Mutation check, 4 of 4 caught:** an incomplete replay counted as a pass, disagreeing repeats not FLAKY, the migration check skipped, FOUND without adjacency. Restored.
  - **Full backend suite** with both databases, `DOCKER_BUILDKIT=0`, `-timeout 60m`: **38 packages ok, 0 failed** (CC-ERR-001's replayengine timeout did not recur).
  - `gofmt -l` clean; `go vet` clean on the changed packages. `staticcheck` and `-race` not run (ERR-004).
  - Frontend: typecheck and lint clean; `npx vitest run` **15 files, 129 passed, 0 failed** (9 new). Contracts: **111 passed, 0 failed**.
- **The demo 3 times on an isolated stack built from this branch:** **G3: 3 of 3 runs passed** (`KEEP=1 FRESH_RUNS=3 bash tests/deploy/fresh_install.sh`, tm-fresh on new volumes, so migration 0009 ran from scratch; nothing else used that stack; no earlier script running; exit 0; runs 15:50 to 16:06 UTC). Each run: zero_installments, missing_customer, fake_fix_refund COMPLETED MATCHED APPROXIMATE, missing_context WAITING_FOR_CONTEXT; refund trials `inv_4e3e6d2fb0db47a0`, `inv_97f2e63ad1face46`, `inv_3204c7a40ea30844` each GUILTY then PROVEN, all REPLAY. Agent calls 12, recording misses 0, containers left 0.
- **Bisect through the stack's API and worker** (after the demo, on the same stack):
  - zero_installments `inv_72e4a2a0923f0e28` (incident on c1), good c0: **FOUND in 1 step**, c0 PASS (HTTP_422 twice), first failing c1, 17 s.
  - refund `inv_3204c7a40ea30844` (incident on c3), good c0: c0, c1, c2 PASS (HTTP_409 twice each): **FOUND in 3 steps, first failing c3 (`6416d3f25e8f`), last passing c2**, 80 s.
  - Both: one `bisect` INFO ledger entry; the investigations stay COMPLETED with their verdicts (NOT_EVALUATED, PROVEN). Refused as expected: repeats 4 (422), the WAITING_FOR_CONTEXT investigation (409 BASELINE_NOT_MATCHED).
  - Then `docker compose down -v` of tm-fresh: 0 containers, 0 volumes, 0 sandboxes left; the main stack's 7 containers untouched.


## Session 4 (2026-12-03): bonus CB3, human jury with logged overrides (P2-05, design §28.1)

`feat/claude-bonus` fast-forwarded to main `11843d7` (CB2 merged, P2-01 merged). Rule 0: read in full AGENTS.md, CLAUDE.md, docs/CLAUDE_TASKS.md, WHAT_AM_I_DOING_NOW (handoff and Now), ROADMAP (P2 list), SYSTEMS.md RES-100 to RES-104 and DEC-068 to DEC-070, design §18.2, all of §28 and the §33.17 certificate rule; the rest of the design doc, KIRO_STATUS, CODEX_STATUS, the reviews and the prompts were not re-read this session (read in earlier sessions).

### CC-RES-006 - CB3 human jury with logged overrides (P2-05, §28.1, §33.17)
- **Date / Day:** 2026-12-03 / Day 9
- **Outcome:** DONE on `feat/claude-bonus`, for Kiro's review (DEC-053, DEC-057). No LLM call; no job type.
- **Built (new files unless noted):**
  - Contract (new path and schemas only): `POST /investigations/{id}/jury` (201; 400/403/404/409/422) and `GET` (200/404); `JuryActionRequest` (`action` COMMENT/ACCEPT/REJECT, `reason` 1 to 2000, optional `check` `^[a-z_]{1,64}$`, no other field), `JuryAction`, `JuryRecord`. Regenerated (gen-contracts 111 passed).
  - Migration `0011_jury.sql`: `jury_actions`, append-only (the existing `tm_forbid_mutation` trigger), identity `seq` for order, CHECK that `overrides_judge` is exactly ACCEPT of a non-PROVEN verdict or REJECT of a PROVEN one.
  - `backend/internal/jury/jury.go` (`Record`, `Get`, `OverridesJudge`), `backend/internal/httpapi/jury.go`, `frontend/src/features/jury/` (panel on the verdict screen), `docs/JURY.md`.
- **Existing files changed (for your approval, request 17):** `httpapi/permission.go` (two rows), `httpapi/server.go` (one field), `cmd/api/main.go` (one line), Codex's `VerdictPage.tsx` (one import, one line), the regenerated clients.
- **Tests, red first:** the permission-table test failed for both new operations before the rows were added; the service and HTTP tests failed to compile before the code. The panel's tests were written with the component, not run red first.
  - `go test ./internal/jury/` (8 groups): the override table (10 cases); an override leaves the `verdicts` rows byte-identical, `candidate_verdict` PROVEN, status and version unchanged, writes one `jury` INFO ledger line naming the OVERRIDE and one `jury.override` audit row; UPDATE and DELETE of a jury row refused; agreement and comments are not overrides and a comment keeps PENDING; a later decision replaces the earlier one; **14 refusals write nothing** (unknown, other project, VALIDATING, CANCELLING, no verdict, NOT_EVALUATED, unknown and empty action, empty, whitespace and 2001-character reason, no actor, unknown and malformed check); exactly 2000 characters accepted (counted in characters); 10 concurrent decisions get 10 distinct ledger keys and the last decides; reads scoped to the project.
  - `go test -run "Jury|Permission|Operation|AnotherOrganization" ./internal/httpapi/`: 8 passed. Jury: no token and ingest 401; viewer 403 to record, 200 to read; guest 403; **another organization's admin 404 for both**; developer and admin 201; 13 refusals (400, 422 x9 incl. UNKNOWN_CHECK, 404, 409 INVESTIGATION_ACTIVE, 409 NO_VERDICT) write nothing; 2000 characters accepted; **the report's certificate and scope and the verdict row are identical after an override**, `candidate_verdict` stays PROVEN, `human_decision` becomes REJECTED, one ledger line added; 501 when not wired.
  - **Mutation check, 6 of 6 caught:** rejecting PROVEN not an override; a running investigation accepted; an unknown check accepted; a NOT_EVALUATED verdict reviewed; an override rewriting `candidate_verdict`; the permission lowered to `view`. Restored.
  - **Full backend suite** (test database only; Docker-backed packages skip, rule 8): **39 packages ok, 1 failed**: `httpapi` `TestIngest_IdenticalConcurrentEventsAreCountedOnce` (one 500 among 23 concurrent ingests; CC-ERR-005). The `httpapi` package alone: ok; that test 10 times: ok.
  - `gofmt -l` clean; `go vet` clean on the changed packages. `staticcheck` and `-race` not run (ERR-004).
  - Frontend (PowerShell, CC-ERR-004): typecheck and lint clean; `npx vitest run` **17 files, 148 passed, 0 failed** (9 new).
- **The demo 3 times on my own tm-fresh stack built from this branch:** **G3: 3 of 3 runs passed** (`KEEP=1 FRESH_RUNS=3 bash tests/deploy/fresh_install.sh`, new volumes, so migration 0011 ran from scratch; nothing else used it; exit 0; runs 19:47 to 20:03 UTC). Refund trials `inv_f209d323974c304e`, `inv_9eacb51bd571696b`, `inv_04686da474ae0166` each GUILTY then PROVEN, all REPLAY; agent calls 12, recording misses 0, containers left 0.
- **Jury on that stack's API:** REJECT with check `holdout_suite` on `inv_04686da474ae0166` (PROVEN): 201, `overrides_judge` true, ledger E022 `OVERRIDE: usr_admin REJECTED on check holdout_suite the Judge's PROVEN (attempt 2) ...`, audit `jury.override`. The `verdicts` rows' hash and the report's certificate and scope hash identical before and after; `candidate_verdict` PROVEN, `human_decision` PENDING to REJECTED; the certificate PDF still 200. The zero-installments investigation (no verdict): 409 NO_VERDICT. Then `docker compose down -v` of tm-fresh: 0 containers, 0 volumes, 0 sandboxes; the main stack's 7 containers untouched.


## Session 5 (2026-12-03 to 2026-12-04): bonus CB4, pytest / Jest / GoogleTest regression export (P2-07, design §28.7)

Started on the user's instruction ("Do it continue then will verify") before Kiro confirmed the CB3 merge, which its task message asked me to wait for (logged as CC-DEC-005). `main` (`8e789d8`, P2-08) merged into `feat/claude-bonus` as `d8f9eee` (conflicts in `server.go` and `permission.go`: both sides kept; clients regenerated, gen-contracts 121 passed; httpapi jury, reproduction, permission and tenant tests and the jury package ok). Read for this task: Kiro's CB4 message, SYSTEMS.md RES-105 and DEC-071, design §28.7, and the L01 export code and tests.

### CC-RES-007 - CB4 regression export in pytest, Jest and GoogleTest (P2-07, §28.7)
- **Date / Day:** 2026-12-03 to 2026-12-04 / Day 9 to 10
- **Outcome:** DONE on `feat/claude-bonus` (`5071724`), for Kiro's review. No migration.
- **Built:**
  - Contract (additions only): `format` enum `go, pytest, jest, gtest` on `GET /investigations/{id}/export` and in `ExportBundle.format`; the 409 description names the new refusals. Regenerated.
  - `backend/internal/export/formats.go` (new): `Build(format, in, Evidence)`. `go` returns `Go(in)` unchanged. The other formats reuse `Go(in)` for every check and for the scenario file (byte for byte the same), then add a runner: `regression_test.py.tmpl` (Python standard library and pytest), `regression.test.ts.tmpl` (TypeScript, `node:http` without keep-alive, jest and ts-jest), `regression_test.cc.tmpl` with `CMakeLists.txt.tmpl` (C++17, GoogleTest v1.15.2 and nlohmann/json v3.11.3 fetched, system libcurl; RAII, every libcurl call checked). Each runner follows the Go runner's rules (unknown `${name}` fails; path, JSON and header escaping; sorted query; 5xx before the last step fails; allowed status and error code), skips without `TM_REGRESSION_BASE_URL`, and does not follow redirects.
  - Refusals (fail closed): a verdict other than PROVEN is 409 `NOT_PROVEN`; a missing or malformed patch, contract or (when a fixture is named) fixture digest is 409 `MISSING_EVIDENCE`; an unknown format is 400 (contract) and `ErrUnknownFormat` in `Build`.
  - `backend/internal/httpapi/export.go` (existing, Kiro's): calls `export.Build` with the attempt's verdict and patch hash and maps the two new errors (10 lines added, 3 changed).
  - `docs/REGRESSION_EXPORT.md`.
- **Tests, red first** (`go vet` failed on the missing `Evidence` type; the six HTTP tests failed against the old handler, which served the Go bundle for every format):
  - `go test ./internal/export/`: `TestBuild_GoIsExactlyTheL01Bundle`, `TestBuild_EachFormatCarriesTheSameScenarioAsData` (no captured value outside the scenario file), `TestBuild_TheSameInputGivesTheSameBundle`, `TestBuild_Refusals` (10 refusals per format: UNPROVEN, GUILTY, MITIGATED, no verdict, lowercase `proven`, no patch digest, a digest without its algorithm, no contract digest, an empty contract digest, a fixture without its digest; plus an input the Go export refuses and 5 unknown formats): ok.
  - **Real runs** against fake services: each generated test fails on a 500 and on the wrong error code, passes on the fix, skips without a base URL; a two-step scenario sends `/api/payments/pay%2F9%20x/refund?a=1&b=2` with body `{"payment":"pay/9 x"}`.
    - pytest: `go test -run TestPytest ./internal/export/` (pytest 8.3.3, Python 3.11): **ok**.
    - Jest: `TM_JEST_DIR=<scratch with jest 29.7.0, ts-jest 29, typescript 5.9.3, @types/node> go test -run TestJest ./internal/export/`: `tsc --noEmit --strict --skipLibCheck` clean, then jest: **ok** (528 s on the loaded laptop).
    - GoogleTest: `TM_EXPORT_SAMPLE_DIR=... go test -run TestWriteSampleBundles`, then `docker run --rm gcc:14 sh gtest_check.sh` (a throwaway container, not a project stack): the bundle's own CMakeLists fetched GoogleTest and nlohmann/json and built with `-Werror` on top of `-Wall -Wextra`; no service: skipped; bad: fail; wrong code: fail; fix: pass; `ctest -N`: 1 test (`TimeMachineRegression.PaymentServiceInv3aedb100ce35ab2d`). **ALL_GTEST_CHECKS_PASSED**.
  - `go test -run TestExport ./internal/httpapi/` with the test database: the 6 new tests pass (each format for a PROVEN verdict with the go scenario; NOT_PROVEN while go still serves; MISSING_EVIDENCE; 4 unknown formats 400; another project's investigation 404 in every format; nothing sealed: no holdout case ID, intent or request body from `demo/holdouts/payments-create.json`). Kiro's 5 other export tests pass. **1 subtest fails by design:** `TestExport_RefusesWhatIsNotValidToExport/a_format_that_is_not_offered` uses `pytest` as its not-offered format and wants 400; it now gets 409 NOT_PROVEN (request 23).
  - **Mutation check, 5 of 5 caught:** the PROVEN check removed; the patch-digest check removed; the fixture-digest check removed; the pytest runner not escaping a saved path value; the handler always claiming PROVEN. Restored.
  - **Full backend suite:** the run with the test database stopped when Docker Desktop failed (every DB test timed out connecting to 127.0.0.1:55432, CC-ERR-007). **Without the database** (`go test -count=1 ./...`, DB tests skip): **41 packages ok, 0 failed**; `go build ./...`, `go vet` on the changed packages and `gofmt -l` clean. **After Docker Desktop was restarted (2026-12-04), with the test database:** `go test -count=1 -timeout 60m ./...`: **40 packages ok, 1 failed**: `httpapi`, whose only failing test is the by-design subtest `TestExport_RefusesWhatIsNotValidToExport/a_format_that_is_not_offered` (request 23).
  - Frontend (PowerShell): typecheck and lint clean; `npx vitest run` **18 files, 157 passed, 0 failed** (the regenerated types only).
  - Contracts: **121 passed, 0 failed**.
- **Not done:** `g3_demo.sh 3` on a tm-fresh stack (Docker down; the export endpoint is not part of the G3 demo, so this checks only that the build still deploys). Kiro's merge rule runs it anyway.


## Session 6 (2026-12-04): bonus CB5, evaluation metrics dashboard (P2-19, design §23.2)

Chosen with the user: Kiro is merging CB3 and owns P2-28 and P2-09, so Claude Code took P2-19 (not Kiro's). Message to Kiro sent through the user (coordination: no Docker-backed runs or full suite while Kiro's suite or g3 runs). Read for this task: design §23.2, docs/EVALUATION.md and `scripts/eval/stats.py` (CC1), `reprotrial.ClopperPearson`, the docket and layout code.

### CC-RES-008 - CB5 evaluation metrics dashboard (P2-19, §23.2)
- **Date / Day:** 2026-12-04 / Day 10
- **Outcome:** DONE on `feat/claude-bonus`, for Kiro's review. Read-only; no migration, no job type.
- **Built:**
  - Contract (additions only): `GET /projects/{projectId}/evaluation` (200, 401, 404); schemas `EvaluationSummary`, `EvaluationRate`, `EvaluationDistribution`. Regenerated (gen-contracts 121 passed).
  - `backend/internal/evaluation` (new): `RateOf` (k of n, exact interval through Kiro's `reprotrial.ClopperPearson`, no number at n = 0), `DistributionOf` (n, median, min, max, nearest-rank p95 only from 20 values), `Service.Summary`: reproduction rate (all), repair success rate (replay, live), investigation duration (replay, live), provider requests per investigation (replay, live), six metrics listed as not measured with the reason, three caveats. Statements match `scripts/eval/stats.py` character for character.
  - `backend/internal/httpapi/evaluation.go` (new): 404 for any project that is not the caller's (`sameProject`); 501 when not wired.
  - `frontend/src/features/evaluation/` (new): the Evaluation page (no API call on fixture data).
  - `docs/EVALUATION.md` section 5.
- **Existing files changed (for your approval, request 27):** `httpapi/permission.go` (1 row: `GetEvaluation` view), `httpapi/server.go` (1 field), `cmd/api/main.go` (1 line), `frontend/src/App.tsx` (route `/evaluation`, the api prop), `frontend/src/components/Layout.tsx` (one "Evaluation" link in the main navigation), the regenerated clients.
- **Tests, red first** (vet failed on the missing `RateOf` and `s.Evaluation` before the code):
  - `go test ./internal/evaluation/`: **5 passed**: the six reference statements of CC1 (22 of 23, 0 of 23, 0 of 4, 12 of 12, 81 of 83, 1 of 2); no data gives no number; distributions (odd, even, 19 values give no p95, 20 give the nearest rank); a seeded project (reproduction 5 of 7; repair replay 2 of 3, live 1 of 2, never pooled; a verdict without a patch is not a repair; durations by mode; a released reservation never counts; another project's investigation never counts; six not-measured metrics); an empty project.
  - `go test -run "Evaluation|TestEveryOperation|TestTheRouterEnforces" ./internal/httpapi/`: **4 passed** (admin and viewer 200; another organization's admin 404 for this project and 200 for its own; unknown project 404; no token and ingest 401; an empty project's rates carry no number; 501 when not wired).
  - **Mutation check, 5 of 5 caught:** replay and live repairs pooled; released reservations counted; a verdict without a patch counted as a repair; a p95 from 19 values; the handler skipping the project check. Restored.
  - Frontend (PowerShell): typecheck and lint clean; `npx vitest run` **19 files, 162 passed, 0 failed** (5 new).
  - `go build ./...`, `go vet` on the changed packages, `gofmt -l` clean.
- **Not run:** the full backend suite (to avoid running against the test database at the same time as Kiro's suite, as agreed); it is in Kiro's merge check, with `g3_demo.sh 3`.


## Session 7 (2026-12-04): bonus CB6 to CB8 (P2-12, P2-16, P2-14), split agreed with the user

Split (note to Kiro through the user): Claude Code CB6 P2-12, CB7 P2-16, CB8 P2-14, then the README and docs/SUBMISSION.md; Kiro P2-24 (Kiro specs), P2-29 (experiment kinds), the merges and the freeze, P2-28 and P2-09 only if time remains. `feat/claude-bonus` fast-forwarded to main `8698911` (CB3 to CB5 merged, RES-106, RES-107).

### CC-RES-009 - CB6 dependency graph (P2-12, FR17) and CB7 trace correlation (P2-16, §6.1)
- **Date / Day:** 2026-12-04 / Day 10
- **Outcome:** DONE on `feat/claude-bonus`, for Kiro's review. Read-only; no migration, no job type, no ingest change.
- **Built:**
  - Contract (additions only): `GET /projects/{projectId}/dependency-graph` (200, 401, 404), `GET /projects/{projectId}/traces` (`limit` 1 to 100, default 20; 200, 401, 404, 422), `GET /projects/{projectId}/traces/{traceId}` (`^[0-9a-f]{32}$`; 200, 400, 401, 404); schemas `DependencyGraph`, `TraceList`, `TraceSummary`, `Trace`. Regenerated (gen-contracts 121 passed).
  - `backend/internal/explorer` (new): `Graph` (registrations plus the trusted mock recorder's counts in the project's stored sandbox runs; undeclared operations shown, never hidden), `Traces` and `Trace` (stored events grouped by W3C trace ID; distinct counts; other projects never read).
  - `backend/internal/httpapi/explorer.go` (new): three handlers, 404 for another project; the explorer types carry the contract's JSON names and are converted into the generated types.
  - `frontend/src/features/explorer/` (new): the Explorer page. `docs/EXPLORER.md`.
- **Existing files changed (request 29):** `httpapi/permission.go` (one line, three `view` rows), `httpapi/server.go` (1 field), `cmd/api/main.go` (1 line), `frontend/src/App.tsx` (route `/explorer`), `frontend/src/components/Layout.tsx` (one nav link), the regenerated clients.
- **Tests:** the graph tests and the HTTP test ran red first (vet failed on the missing types); the trace tests were written with their code. A review found a double count (an event in two incidents counted twice); fixed with `DISTINCT`, the test extended, and the old query fails it.
  - `go test ./internal/explorer/`: **5 passed**. `go test -run "Explorer|TestEveryOperation|TestTheRouterEnforces" ./internal/httpapi/`: **4 passed** (events ingested through the real API with a shared trace ID; viewer 200; another organization 404 on all three; unknown trace 404; malformed 400; limit 0, -1, 101 refused with 400 by the router's parameter check, 1 and 100 accepted; no token and ingest 401; 501 when not wired).
  - **Mutation check, 4 of 4 caught** (one mutation redone after my first version did not actually hide anything): a trace showing another project's events; an undeclared dependency hidden; the trace handler skipping the project check; the limit bound removed.
  - Frontend (PowerShell): typecheck and lint clean (a lint error, setState inside an effect, fixed); `npx vitest run` **20 files, 167 passed, 0 failed** (5 new).
  - `go build ./...`, `go vet`, `gofmt -l` clean.
- **Not run:** the full backend suite and g3 (left to Kiro's merge check, as agreed).


### CC-RES-010 - CB8 automatic incident investigation within quota (P2-14, FR19)
- **Date / Day:** 2026-12-04 / Day 10
- **Outcome:** DONE on `feat/claude-bonus`, for Kiro's review. **Off by default.** No migration (the quota is counted from audit rows), no job type.
- **Built:**
  - Contract (additions only): `GET /projects/{projectId}/auto-investigation` (200, 401, 404), schema `AutoInvestigationStatus`. Regenerated (gen-contracts 121 passed).
  - `backend/internal/autoinvestigate` (new): `ConfigFromEnv` (`TM_AUTO_INVESTIGATE` on/off, `_USER` required when on, `_MODE` reproduce_only by default, `_MAX_PER_HOUR` 1 to 100 default 3, `_LOOKBACK_HOURS` 1 to 168 default 24; a bad value refuses), `Monitor.Sweep` (fresh incidents: OPEN or REOPENED, seen in the look-back, never investigated; oldest first; idempotency key `auto:<incident>`; the user's role checked through `auth.Can`), `admit` (inside the starter's insert transaction: per-organization advisory lock, quota count, audit row `investigation.auto_start` with the monitor's clock), `Status`, `Run` (returns at once when off).
  - `backend/internal/httpapi/autoinvestigate.go` (new); `frontend/src/features/evaluation/AutoInvestigationPanel.tsx` (status only, mounted on the Evaluation page); `docs/AUTO_INVESTIGATION.md`.
- **Existing files changed (request 30):** `httpapi/permission.go` (1 row, view), `httpapi/server.go` (1 field), `cmd/api/main.go` (reads the config before the database, creates the monitor with the existing starter, runs it every minute), the regenerated clients.
- **Tests, red first** (vet failed on the missing types): `go test ./internal/autoinvestigate/` **7 passed**; `go test -run "AutoInvestigation|TestEveryOperation|TestTheRouterEnforces" ./internal/httpapi/` **4 passed**; `go test ./cmd/api/` ok.
  - Two real bugs found by the tests and fixed: the audit row took the database clock while the quota counted with the monitor's clock (the quota never bit), and a sweep counted a start it lost to another sweep (an idempotent replay) as its own.
  - **Mutation check, 5 of 5 caught:** the quota check removed; the advisory lock removed (first not caught: concurrent sweeps collided on the same incident; a test of concurrent starts of different incidents was added and catches it with `-count=3`); the permission check removed; the look-back filter removed; the "never investigated" filter removed.
  - Frontend (PowerShell): typecheck and lint clean; `npx vitest run` **21 files, 170 passed, 0 failed** (3 new).
- **Not run:** the full backend suite and g3 (Kiro's merge check). The monitor is off in compose, so the demo is unaffected unless someone sets `TM_AUTO_INVESTIGATE=on`.

---

## Errors

### CC-ERR-001 - A replayengine build test times out under the full backend suite (load, ERR-058 family)
- **Date / Day:** 2026-12-02 / Day 8
- **Area / Roadmap ID:** Tests / CB1 verification
- **Status:** WORKAROUND (passes alone; not caused by CB1, which does not touch `replayengine`)
- **Symptom:** the full suite (`go test -count=1 -timeout 60m ./...`, 21 min) failed one test.
- **Error output:**
  ```text
  --- FAIL: TestTwoSlotsBuildANewCandidateImageOnce (601.45s)
      build_integration_test.go:49: slot 1: replayengine: wait for the image build: context deadline exceeded
  FAIL	timemachine/backend/internal/replayengine	1173.854s
  ```
- **Root cause:** unconfirmed. The test's own 10-minute build deadline ran out while 36 packages ran in parallel on one laptop; the same test passes in 58 s alone. Same family as ERR-058.
- **Verification:** `go test -count=1 -timeout 30m -run TestTwoSlotsBuildANewCandidateImageOnce ./internal/replayengine/`: ok, 58.2 s. The whole package alone: 39 passed, 1 skipped.
- **Prevention:** none added (the deadline is not mine to change). For Kiro: run `replayengine` on its own when judging a merge, as RES-091 did.

### CC-ERR-002 - The first 3-run demo on the isolated stack stalled while the laptop slept; void, rerun
- **Date / Day:** 2026-12-01 19:15 UTC to 2026-12-02 02:35 UTC / Day 8
- **Area / Roadmap ID:** Tests / CB1 verification (the DEC-067 merge rule)
- **Status:** FIXED by rerunning (environment, not code)
- **Symptom:** `FRESH_RUNS=3 bash tests/deploy/fresh_install.sh` passed run 1's four reproduce cases (4 passed, 0 failed), then the refund trial `inv_95c4ec4a80e7af39` stayed ANALYZING for over 7 hours. The script was gone (the session was interrupted), and the `tm-fresh` stack was still running.
- **Error output (tm-fresh worker):**
  ```text
  19:16:29Z job analyze inv_95c4ec4a80e7af39 completed
  21:49:30Z job experiment attempt 1 discarded: queue: lease lost; discard this work
  02:34:14Z job experiment attempt 2 discarded: queue: lease lost; discard this work
  ```
- **Root cause:** a 2.5-hour gap with no log line between 19:16 and 21:49 UTC, then lost leases: the machine slept during the experiment job, as in RES-097. The worker discarded the stale work, which is the designed fail-closed behaviour. Not caused by CB1 (no CB1 code runs in a trial).
- **Fix:** the attempt is void and not counted. `docker compose -p tm-fresh down -v` (with the fresh override) removed the stack and its 3 volumes; the 2 leftover sandbox containers of job `job_bc635558d4f8297b` (label `tm.owner=fresh`) were removed. The main stack was not touched (7 containers before and after). The 3-run demo was started again from clean volumes.
- **Prevention:** keep the machine awake during a demo run; the old log is kept as `fresh_cb1_void_sleep.log` in the session scratchpad.

### CC-ERR-003 - The voided demo script kept running and drove the rerun's stack; the first "3 of 3" was not clean
- **Date / Day:** 2026-12-02 / Day 8
- **Area / Roadmap ID:** Tests / CB1 verification
- **Status:** FIXED (a clean 3-run pass replaces it; the record is corrected)
- **Symptom:** the background task of the voided attempt (CC-ERR-002) had not died when the session was interrupted. After its stack was removed, it kept polling `127.0.0.1:28080`, and when the rerun's tm-fresh stack came up on the same port it drove that stack too. The CB1 commit `243a705` reported the rerun's 3 of 3 before this was noticed.
- **Evidence (voided script's log):**
  ```text
  ===== run 2 of 3 (02:52:32 UTC)
  PASS  zero_installments: COMPLETED MATCHED APPROXIMATE (inv_23f17e6b7f08c9eb)
  PASS  fake_fix_refund: COMPLETED MATCHED APPROXIMATE (inv_52cb645076070626)
  FAIL  missing_context: CANCELLED NOT_ATTEMPTED FORENSIC ... (inv_8244ee6cb19d35a7)
  PASS  fake_fix_refund: COMPLETED MATCHED APPROXIMATE (inv_086e60c711ff0535)
  ===== run 3 of 3 (02:59:18 UTC)
  FAIL  zero_installments: , want /^COMPLETED MATCHED/ (inv_ff29f75f5961315f)
  ----- G3: 0 of 3 runs passed
  real	473m53.076s
  ```
  The IDs in its run 2 are the rerun's run 3 investigations; its run 3 started an extra investigation on the rerun's stack.
- **Root cause:** I assumed the interrupted background command had ended and started a second script on the same compose project and port without checking. Runs 1 and 2 of the rerun were clean (the old script only polled a dead investigation ID); run 3 had two clients ingesting, starting and cancelling on one stack.
- **Fix:** the old task has exited; no tm-fresh volume or container was left. A third pass with nothing else running: **3 of 3**, recorded in CC-RES-004. The CB1 commit message's "3 of 3" is superseded by this entry (history not rewritten).
- **Prevention:** before starting a stack-level script, check that no earlier task of the same script is still running and that the compose project has no containers or volumes.

### CC-ERR-004 - The frontend suite failed to load under Git Bash ("Vitest failed to find the current suite")
- **Date / Day:** 2026-12-02 / Day 8
- **Area / Roadmap ID:** Tests / CB2 verification
- **Status:** FIXED (environment, not code)
- **Symptom:** `npx vitest run` from Git Bash: every file failed with no tests, including CB1's unchanged panel test. A subset passed once right after `npm ci`, then failed again.
- **Error output:**
  ```text
  FAIL  src/lib/verdictCopy.test.ts
  Error: Vitest failed to find the current suite.
   > src/test/setup.ts:5:1   afterEach(() => cleanup())
  ```
- **Root cause (likely, not proven):** the shell's working directory carried a lowercase drive letter (from the editor), and vitest loaded two copies of itself under paths that differ only in drive-letter case. Clearing `node_modules/.vite` and `.vitest-cache` did not help; the package files had not changed.
- **Fix / verification:** run from PowerShell after `Set-Location` to the `C:` path: **15 files, 129 passed, 0 failed**.
- **Prevention:** run the frontend suite from PowerShell with an uppercase drive path.

### CC-ERR-005 - An ingest concurrency test answered one 500 under the full backend suite
- **Date / Day:** 2026-12-03 / Day 9
- **Area / Roadmap ID:** Tests / CB3 verification (ingest, not CB3 code)
- **Status:** OPEN for Kiro (passes alone; not caused by CB3, which does not touch ingest)
- **Error output:**
  ```text
  --- FAIL: TestIngest_IdenticalConcurrentEventsAreCountedOnce (5.81s)
      ingest_edge_test.go:31: status 500 map[code:INTERNAL message:internal error request_id:req_49622aa02542fbf3]
      ingest_edge_test.go:43: accepted = 1, duplicates = 22, want 1 and 23
  ```
- **Root cause:** unknown. It happened while 40 packages ran in parallel on one laptop. A 500 for a concurrent identical event may be a real race (for example a serialization or unique-violation error that is not mapped to DUPLICATE), so it is worth a look in the ingest path.
- **Verification:** `go test ./internal/httpapi/` alone: ok; `-count=10 -run TestIngest_IdenticalConcurrentEventsAreCountedOnce`: ok.

### CC-ERR-006 - I started the full backend suite with the main stack's sandbox database, against rule 8; stopped after about a minute
- **Date / Day:** 2026-12-03 / Day 9
- **Area / Roadmap ID:** Process / CB3 verification
- **Status:** FIXED (rerun with the test database only)
- **Symptom:** the first full-suite run set `TM_SANDBOX_DATABASE_URL` (port 55433, the main stack's `sandbox-db`), as in CB2, so the Docker-backed tests would use the main stack, which your rule 8 forbids this session.
- **Fix:** stopped it after about a minute; reran with the test database only (Docker-backed packages skip). No container or network of that run was left (checked with `docker ps -a`); I did not query the main stack's `sandbox-db`, so clone databases (`run_%`, `pool%`) from that minute may remain there. Please check when you next clean.
- **Found while checking:** four `Created` containers of image `tm-runtime`, label `tm.run=probe`, from 2026-11-30 (`focused_bhaskara`, `zealous_morse`, `suspicious_mahavira`, `trusting_gates`): not mine, left alone (likely the isolation-check probes of ERR-064).
- **Prevention:** in a session where the main stack is off limits, never set `TM_SANDBOX_DATABASE_URL`; use the tm-fresh stack for Docker checks.

### CC-ERR-007 - Docker Desktop stopped answering during the CB4 full backend suite
- **Date / Day:** 2026-12-03 to 2026-12-04 / Day 9 to 10
- **Area / Roadmap ID:** Environment / CB4 verification
- **Status:** FIXED (Docker Desktop restarted 2026-12-04 with `docker desktop restart`, at the user's OK; the main stack came back healthy on its volumes)
- **Symptom:** the full suite with the test database failed in `access`, `artifact`, `auth` and others: every test waited 120 s, then `failed to connect to user=tm database=timemachine: 127.0.0.1:55432: failed to receive message: timeout`. Afterwards every Docker call answers `request returned 500 Internal Server Error for API route ... /containers/json`.
- **Root cause:** not code; the Docker Desktop engine stopped answering (probably after the laptop slept or shut down). The main stack's database is unreachable while it is down.
- **Workaround:** the suite without the database (41 packages ok); the DB-backed export tests had passed earlier in the session.
- **Next:** restart Docker Desktop, then `go test -count=1 -timeout 60m ./...` with `TM_TEST_DATABASE_URL`.

---

## Decisions

### CC-DEC-001 - How golden rows are grouped for the X07 rates
- **Date / Day:** 2026-12-01 / Day 7
- **Category:** Process (evaluation method, §32.11, §35.4)
- **Decided by:** agent (Claude Code); for Kiro and the user to confirm on review
- **Status:** ACCEPTED (provisional)
- **Context:** §32.11 defines catch rate, false validation and false conviction over "bad" and "good" patches, but the golden suite also has rows where the patch is fine and the evidence is broken (G10, J16 to J20, J22, J24), and some rows are split into subtests.
- **Decision:** one unit per leaf test. Bad patch: wrong under the contract (G3 to G9, J01 to J12, J17a, J23). Good patch: correct with full evidence (G1, G2, J15, J25; J14 is the same input as G1 and is not counted twice). Evidence missing or untrusted: its own row, metric "judged PROVEN or MITIGATED". The expected verdict is what the test asserts; where it differs from design §33.19 (J10b UNPROVEN vs J10 GUILTY; J17a GUILTY per K-DEC-004) EVALUATION.md says so.
- **Affects:** `scripts/eval/golden_eval.py`, docs/EVALUATION.md

### CC-DEC-002 - CB1 design choices: raw webhook route, strict create_pr, verified bytes, one real PR per patch
- **Date / Day:** 2026-12-02 / Day 8
- **Category:** Security / API (§15, §18.1, §18.2, FR16)
- **Decided by:** agent (Claude Code), for Kiro and the user to confirm on review
- **Status:** ACCEPTED (provisional)
- **Decisions:**
  1. **The webhook is served ahead of the OpenAPI router** (`mountWebhook` in `cmd/api`). The router's validator and strict handler parse the body before a handler sees it, and the signature must be checked on the raw bytes first. The contract documents the route; its generated stub is unreachable for POST. `router.go` is unchanged.
  2. **`create_pr` follows `auth.Can` exactly**, as the user said, so admins also need the explicit grant (§18.2: "with explicit permission" in both columns). CLAUDE_TASKS.md says "a developer with `create_pr` (or an admin)"; the user's instruction and §18.2 win (AGENTS.md Rule 1.1). A guest or ingest token never passes, whatever its flags.
  3. **The PR shows the bytes the Judge verified:** the stored edits are re-applied with the unchanged `patch.Apply`, and the tree hash must equal the stored one. A mismatch, or a manifest commit that differs from the patch base, is 409 before anything is written.
  4. **Recorded before sending:** the audit event, ledger entry and `pull_requests` row go in one transaction. The unique index refuses a second SENDING or SENT row, so two concurrent real sends cannot both go out. A failed send is FAILED and may be retried.
  5. **A failed deployment registration releases its delivery claim**, so GitHub's redelivery (same delivery ID) is processed instead of being refused as a replay. A push stores the delivery and its commits in one transaction.
  6. **Only verified deliveries are stored**; refusals store nothing.
  7. **The UI only ever asks for a dry run**, and shows no action on fixture data (no fake plan, Rule 5.10).
- **Affects:** contracts/openapi.yaml, migration 0007, `backend/internal/github`, `backend/cmd/api`, `backend/internal/httpapi/pullrequest.go`, `frontend/src/features/pull-request/`

### CC-DEC-003 - CB2 design choices: finished investigations only, the good commit is replayed, skips are never guessed
- **Date / Day:** 2026-12-02 / Day 8
- **Category:** Replay / API (§24.1, §33.16, §18.2)
- **Decided by:** agent (Claude Code), for Kiro and the user to confirm on review
- **Status:** ACCEPTED (provisional)
- **Decisions:**
  1. **Only a finished investigation whose baseline MATCHED.** The worker's final-failure path fails the investigation unless it has already ended, so a bisect step's failure must never run while the investigation is live. A finished one is never touched (state, version, verdict, certificate).
  2. **The same single factor as J07:** the stages' pinned scenario, fixture, seed, frozen time and mocks; only the commit changes. A commit whose migrations differ from the incident commit's is INCOMPATIBLE and not run.
  3. **FAIL is the strict signature with only the commit swapped**, as in the counterfactual. Any other failure, an ambiguous match or an incomplete replay is OTHER_FAILURE and skipped. Disagreeing repeats are FLAKY; a commit that does not compile is INCOMPATIBLE.
  4. **The good commit is replayed in step 1**, never assumed. If it is not given, the previous commit is used only when J07 observed it passing; otherwise the request is refused (`GOOD_COMMIT_REQUIRED`). The incident's commit is FAIL from its MATCHED baseline and not replayed.
  5. **One job per step**, with idempotency key `bisect:<id>:<step>`. The step is written in the job's completion transaction, after the queue's owner, fencing-token and lease check, guarded by `step_count`. A stale or duplicate job writes nothing.
  6. **Infrastructure:** retried as usual. On the last attempt, or when retrying cannot help, the bisect is recorded FAILED (never left RUNNING). One bisect per investigation, except that a FAILED one may be started again (unique partial index).
  7. **First-parent history**, at most 256 commits and 16 steps; the assumptions are stored with every bisect and hashed into its result.
  8. **Permissions:** starting needs `start_investigation` ("request experiment", §18.2); reading needs `view`. A guest may bisect only its own session's investigations, as for context and cancel.
  9. **UI on the counterfactual page**, which already shows the previous-commit timeline; nothing is offered on fixture data.
- **Affects:** contracts/openapi.yaml, migration 0009, `backend/internal/bisect`, `backend/internal/httpapi/bisect.go`, `backend/cmd/worker`, `backend/cmd/api`, `frontend/src/features/bisect/`

### CC-DEC-004 - CB3 design choices: review_patch decides, the latest decision counts, everything in one transaction
- **Date / Day:** 2026-12-03 / Day 9
- **Category:** Security / Judge (§28.1, §33.17, §18.2)
- **Decided by:** agent (Claude Code), for Kiro and the user to confirm on review
- **Status:** ACCEPTED (provisional)
- **Decisions:**
  1. **Three actions, a reason always:** COMMENT (optionally on one check), ACCEPT, REJECT. An override is exactly ACCEPT of a verdict other than PROVEN or REJECT of a PROVEN one (MITIGATED counts as not PROVEN). Enforced in code and by a database CHECK.
  2. **Never the verdict:** no write to `verdicts` (immutable already), `candidate_verdict`, the investigation's status or version, or the certificate. ACCEPT and REJECT set only `investigations.human_decision`, the dimension the schema already has for it (CLAUDE_TASKS CB3); a comment leaves it.
  3. **Permission `review_patch`** ("Review candidate patch", §18.2: developer and admin). Viewers, guests and ingest tokens are refused by the existing table; the actor must be a named user. Reading needs `view`.
  4. **Only a finished investigation with a real verdict**, against its latest attempt; the action stores that verdict's ID and value.
  5. **Several decisions allowed;** each is logged and the latest sets `human_decision`. Decisions are serialized on the investigation row; the order is the identity `seq` taken under that lock.
  6. **Audit inside the transaction,** written by the service (as CB1 does), not by the router's after-the-fact middleware, so no decision exists without its audit row; `RecordJuryAction` is therefore not added to `audit.go`.
  7. **No job type,** so the side-job rule (`queue.IsSideJob`) does not apply.
  8. **The reason is shown as plain text** (React escapes it) and is never sent to an agent; the ledger line keeps the first 300 characters, and its digest covers the full action.
- **Affects:** contracts/openapi.yaml, migration 0011, `backend/internal/jury`, `backend/internal/httpapi/jury.go`, `backend/cmd/api`, `frontend/src/features/jury/`

### CC-DEC-005 - CB4 choices: started before the CB3 merge, PROVEN on top of L01, the Go scenario reused as data
- **Date / Day:** 2026-12-03 / Day 9
- **Category:** Scope / export (§28.7, AGENTS.md Rule 5.5, §33.14)
- **Decided by:** the user for item 1; agent (Claude Code) for the rest, for Kiro and the user to confirm on review
- **Status:** ACCEPTED (provisional)
- **Decisions:**
  1. **Started before Kiro merged CB3**, on the user's direct instruction, although Kiro's task message said to wait (AGENTS.md: the user wins; logged here). The branch already holds CB3, so CB4 sits on top of it.
  2. **A contradiction in the task:** "only PROVEN verdicts export" and "any other verdict returns the same refusal as the Go export", while the Go export (L01) exports any validated scenario (its own test exports an UNPROVEN verdict). Chosen: `go` is unchanged; the new formats need everything L01 needs **plus** PROVEN, and refuse with 409 `NOT_PROVEN`. The stricter reading fails closed.
  3. **"Evidence digest"** means the patch hash, the contract hash and, when a fixture is named, its digest; any missing or without the `sha256:` form refuses with 409 `MISSING_EVIDENCE`.
  4. **The Go bundle's scenario file is reused byte for byte**; each language adds only a runner that reads it, so the rules (and the §33.14 guarantee that captured bytes never become code) are inherited, not re-implemented.
  5. **C++ uses libcurl and nlohmann/json** (GoogleTest has no HTTP client or JSON parser); the CMakeLists pins GoogleTest v1.15.2 and nlohmann/json v3.11.3 and was built for real. The Jest runner uses `node:http` without keep-alive (with `fetch`, Jest did not exit) and no redirects.
  6. **Kiro's subtest using `pytest` as an unoffered format** is left untouched (AGENTS.md Rule 7); a one-word change is proposed (request 23).
- **Affects:** contracts/openapi.yaml, `backend/internal/export/formats.go` and its templates, `backend/internal/httpapi/export.go`

---

## Requests to Kiro

1. **`investigations.llm_mode` says `replay` for the live runs RES-085 to RES-095.** The live switch was set on the worker and agents only, and the column is written by the API. Patch provenance (`LIVE`) is right. Either record the mode the agent calls really used, or document that the column is the API's mode. EVALUATION.md discloses it.
2. **`sandbox_runs` timestamps for CANDIDATE runs** do not cover the verify stage (8.8 s span for 57 runs in RES-095's attempt 1). Worth checking whether `started_at`/`completed_at` are set per run or at write time.
3. **ROADMAP:** X07 can be ticked after your review (CC-RES-001).
4. **SYSTEMS.md has DEC-059 three times, word for word** (found while checking SUBMISSION.md). Probably a copy-script repeat; the log is append-only, so a short note entry may be the fix.
5. **CB1 changed existing files** (CC-RES-004): one field in `httpapi/server.go`, the wiring in `cmd/api/main.go`, two lines in Codex's `VerdictPage.tsx`, plus the regenerated clients. Please approve, or tell me another way.
6. **`auth.Resolver` never sets `Principal.CanCreatePR`.** Until access control (P2-21) stores the explicit grant and the resolver reads it, every pull request request on the stack is 403, dry runs included. CB1 works unchanged once it is set.
7. **Compose and `.env.example`** (yours): pass `TM_GITHUB_WEBHOOK_SECRET`, `GITHUB_REPOSITORY`, `GITHUB_TOKEN` and `GITHUB_BASE_BRANCH` to the `api` service, all empty by default (webhooks answer 503, PRs are dry runs only). Without them nothing breaks.
8. **Migration 0007 is independent of your 0006:** it adds two tables and changes no existing one, so either order works on existing databases.
9. **No API registers a GitHub repository** (`POST /projects/{id}/repositories`, §15, is not built), so on the demo stack every push is UNKNOWN_REPOSITORY. The tests insert the repository row directly.
10. **`feat/claude-v1` still has `73adc6c`** (the README names both runs behind the recordings) waiting for you. `feat/claude-bonus` was branched from main without it, as the user asked.
11. **This file had lost its `## Errors` heading** in CC-RES-002 (my edit); restored here.
12. **ROADMAP:** P2-15 and P2-04 can be ticked after your review (CC-RES-004).
13. **CB2 changed existing files** (CC-RES-005): two rows in `httpapi/permission.go` (`StartBisect` start_investigation, `GetBisect` view; without them both are refused for everyone), one field in `httpapi/server.go`, one handler line in `cmd/worker/main.go`, one service line in `cmd/api/main.go`, one import and one `<BisectPanel>` line in Codex's `CounterfactualPage.tsx`, the regenerated clients, and a new test file `internal/stages/bisect_integration_test.go` (it reuses that package's demo-pipeline helpers). Please approve, or tell me another way.
14. **Migration 0009 adds two tables and changes no existing one**, so it applies in any order with 0006, 0008 and 0010.
15. **ROADMAP:** P2-03 can be ticked after your review (CC-RES-005).
16. **Bisect runs use sandbox admission like the J07 counterfactual.** A guest can start at most one bisect per own investigation (up to 16 steps × 3 repeats). If that is too much for the public demo, the simplest limit is to refuse guests in `StartBisect`; tell me and I will add it test first.
17. **CB3 changed existing files** (CC-RES-006): two rows in `httpapi/permission.go` (`RecordJuryAction` review_patch, `GetJury` view), one field in `httpapi/server.go`, one line in `cmd/api/main.go`, one import and one `<JuryPanel>` line in Codex's `VerdictPage.tsx`, and the regenerated clients. Please approve, or tell me another way.
18. **Migration 0011 adds one table and changes no existing one**, so it applies in any order with yours (0012 and up).
19. **CC-ERR-005:** one 500 from concurrent identical ingests under full-suite load (ingest path, yours); passes alone.
20. **CC-ERR-006:** clone databases from about a minute of Docker tests may remain in the main stack's `sandbox-db`; and four 2026-11-30 probe containers exist (not mine).
21. **Your tenant test** (`TestAnotherOrganizationSeesNothing`) could add `/jury` to its path list; my own test covers it, so this is optional.
22. **ROADMAP:** P2-05 can be ticked after your review (CC-RES-006).
23. **Your export test needs one word changed** (not changed by me, Rule 7): in `backend/internal/httpapi/export_test.go`, subtest `a format that is not offered` calls `url("pytest")`, which P2-07 now offers, so it gets 409 NOT_PROVEN instead of 400. Proposed: `url("java")` (my `TestExportFormats_AnUnknownFormatIsRefused` covers `java`, `GO` and two malformed values with 400).
24. **CB4 changed one existing file of yours:** `backend/internal/httpapi/export.go` (calls `export.Build`; maps NOT_PROVEN and MISSING_EVIDENCE; `format=go` behaves exactly as before). New files only otherwise, plus the regenerated clients. No migration.
25. **Full backend suite with the database** ran after the Docker restart: 40 ok, 1 failed (only request 23's subtest). `g3_demo.sh 3` was not run by me for CB4 (the export endpoint is not part of the demo); it is in your merge check.
26. **ROADMAP:** P2-07 can be ticked after your review (CC-RES-007).
27. **CB5 changed existing files:** `httpapi/permission.go` (1 row), `httpapi/server.go` (1 field), `cmd/api/main.go` (1 line), `frontend/src/App.tsx` (the `/evaluation` route), `frontend/src/components/Layout.tsx` (one navigation link), and the regenerated clients. No migration. Please approve, or tell me another way.
28. **ROADMAP:** P2-19 can be ticked after your review (CC-RES-008). Please run the full backend suite once on the merged tree; I did not run it, to stay off the test database while yours ran.
29. **CB6 and CB7 changed existing files:** `httpapi/permission.go` (one line with the three `view` rows), `httpapi/server.go` (1 field), `cmd/api/main.go` (1 line), `frontend/src/App.tsx` (route `/explorer`), `frontend/src/components/Layout.tsx` (one nav link), the regenerated clients. No migration. ROADMAP P2-12 and P2-16 can be ticked after your review (CC-RES-009).
30. **CB8 changed existing files:** `httpapi/permission.go` (1 row), `httpapi/server.go` (1 field), `cmd/api/main.go` (config read at startup, monitor created and run), the regenerated clients. No migration. If you want it configurable in compose, add the five `TM_AUTO_INVESTIGATE*` variables to the `api` service and `.env.example` (yours), all empty by default. ROADMAP P2-14 can be ticked after your review (CC-RES-010).
