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
