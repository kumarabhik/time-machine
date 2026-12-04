# What Am I Doing Now

> The live status board. Updated at the **start** and **end** of every task, and before any long operation.
> If a chat is compacted or a new window starts, this file is the handoff: read it right after [AGENTS.md](AGENTS.md).
> When a roadmap item turns `[x]` in [ROADMAP.md](ROADMAP.md), **remove it from this file** (its result goes to [SYSTEMS.md](SYSTEMS.md)).

**Last updated:** 2026-12-03 21:40 IST (session 13, after an unexpected laptop shutdown) · calendar Day 9 of 10 · Phase: bonus (P2), v1 complete · Design **v3.2** (§35)
**Updated by:** Kiro (owns this file since DEC-050)
**Gates:** **G1 PASSED** (RES-020) · **G2 PASSED** (RES-022) · next is **G3**: full demo end to end 3× in a row

---

## HANDOFF to session 12 (written 2026-12-02, end of session 11)

Read this first, then Rule 0. State on `main` (all committed, nothing pushed):
- **v1 complete** (user). Bonus split DEC-068: Kiro P2-21 done, P2-23 done, **P2-01 in progress** (contract `78fe41b` only; next: migration 0010, `internal/branch`, `branch` job stage, handlers, UI, test first). Claude Code: CB1 merged; **CB2 (P2-03 bisect) in progress on `feat/claude-bonus`, not committed yet**, it will report with its full suite and a 3-run demo on its own `tm-fresh` stack (do not load Docker on the main stack while that runs, ERR-063). Then CB3 (P2-05 jury). Codex: idle by the user's choice.
- **First task of session 12: P2-02.** The user copied the MCP entry into `.kiro/settings/mcp.json` (server `time-machine`, `node mcp/dist/src/index.js`, token from `${TM_API_TOKEN}`). Kiro may not write `.kiro/settings/` (permission rule): never work around it. Steps: call the `time-machine` MCP tool `list_incidents` (read only) from Kiro; if it answers, add a dated KIRO_LOG entry ("MCP server used from Kiro", tool, result), a RES in SYSTEMS.md, tick P2-02 in ROADMAP. If the server is not loaded or the token is missing, say exactly what is missing and stop; do not start investigations through MCP without the user asking.
- **Open questions for the user:** J10 golden case (design says GUILTY, the test asserts UNPROVEN for its second subtest): keep as is?
- **Run rules learned this session:** warm the stack before timed demos; never run two test scripts against one stack (CC-ERR-003); `g3_demo.sh 3` after every merge; check `docker ps` and running `bash` processes before starting a stack.
## Now
**Session 13 (2026-12-03, Day 9), Kiro CLI on main, after an unexpected shutdown:**
- [x] State: main `8e789d8`, clean, origin/main `6374303` (nothing pushed). Stack restarted by the user at 21:12 IST, 7 containers up. api/worker images built 2026-12-02 20:06 UTC, after the last backend commit; `schema_migrations` has 0001 to 0010 and 0012. Frontend image (2026-12-02 04:13 UTC) predates the P2-01/P2-08 UI: rebuild after the merge.
- Leftovers seen, not removed: 4 Created `tm.run=probe` containers (image d586e05dd678, 2026-11-30); `tm-chaos-net`; sandbox-db clones from CC-ERR-006 to check. No bash processes running; 3 node processes (2 from 21:08 today, 1 from 2026-11-30).
- [x] **CB3 (P2-05) merged and verified (RES-106):** backend 41 ok, frontend 157 passed, G3 3 of 3. Not pushed.
- [x] **CB4 + CB5 (P2-07, P2-19) merged and verified (RES-107):** backend 42 ok, frontend 162 passed, G3 3 of 3. Not pushed.
- [x] **P2-28 done (RES-108, DEC-073):** ledger hash chain + anchor, backend 42 ok, frontend 169, G3 3 of 3; committed on main, not pushed.
- [x] **CB6 to CB8 (P2-12, P2-14, P2-16) merged and verified (RES-109):** backend 44 ok, frontend 177, G3 3 of 3.
- [x] **P2-09 done (RES-110, DEC-074):** merged `c8ca86c`; backend 45 ok, frontend 188, G3 3 of 3 (ERR-067: first attempt lost to laptop sleep). Not pushed. Kiro's DEC-067 list is complete. Open: P2-33 (unassigned since Claude Code took CB6 to CB8), P2-24 (needs specs generated inside Kiro), the submission freeze.
- Next: CC-ERR-005 (ingest 500 under concurrent identical events), then P2-28 (migration 0013). Claude Code next: decided by the user (P2-07 vs README/submission update).

**Session 12 (2026-12-02), Kiro CLI on main:**
- [x] P2-02 done (RES-102): MCP `list_incidents` answered (5 OPEN incidents), KIRO_LOG + ROADMAP ticked (`31c9491`). No investigation was started through MCP.
- [x] P2-01 and P2-03 done and verified on the main stack (RES-104): branch Docker test, check_isolation 16/0, G3 3 of 3. CB2 merged. **Next (DEC-067):** P2-08 flaky-failure trials, P2-28 hash-linked ledger, P2-09 mutation testing. Claude Code next: CB3 (P2-05 jury) when the user says go. Open for the user: DEC-070 (who may ask for a branch), J10 golden case.
- [x] P2-08 done (RES-105, DEC-071). **Next (DEC-067):** P2-28 hash-linked evidence ledger with an external anchor, then P2-09 mutation testing of Prosecutor tests. Claude Code: CB3 (P2-05 jury) on `feat/claude-bonus`, migration 0011; review and merge it when it reports. Open for the user: DEC-070, DEC-071, J10 golden case.

**Session 10 (2026-11-28, after a compaction), Kiro on main:**
- [x] Rule 0 re-read: AGENTS, WHAT_AM_I_DOING_NOW, ROADMAP, PLAN_10_DAYS, docs/WORK_SPLIT, the spec's tasks.md, design §35 in full. SYSTEMS.md and the rest of the design doc were read earlier this session and only checked for the latest entries.
- [x] **J10 `repeat_policy`** done (RES-073, DEC-055: 63.2%, not 63%). Contract `b3d8c40`. For Codex: VerdictPage reads `repeat_policy` as a string; it is an object with `statement`.
- [ ] Next: S09 rule 5 needs a user decision first (which measured runs feed the estimate; see the question in the session reply). Then ERR-037 proposal, J09, L01.
- **User 2026-11-28:** rule 5 is Kiro's call (chose option B: attempt 1 uses the per-run formula, later attempts the previous attempt's measured duration, plus the agent deadline; DEC-056). **One live Groq run approved** (D09).
- [x] **Live run (D09):** RES-074, `inv_3aedb100ce35ab2d` COMPLETED, verdict UNPROVEN (4 Prosecutor cases, no `request_override`). Stack back in replay. Live candidates in `%TEMP%\tm_live_recordings_inv_3aedb100ce35ab2d\` (Codex turns them into recordings).
- [x] ERR-045 fixed (one build per tag, warm per-commit Go cache): 147 s → 28.8 s.
- [x] Codex merge 3 (RES-075, `76ddb1a`); scope "vv3.1" fixed. Next Codex prompt is in RES-075 "For Codex".
- [x] S09 rule 5 (RES-076, DEC-056); J03 ticked.
- [ ] **Next:** S09 rule 4 report names the mode; ERR-037 proposal (ask before changing the Judge's timeout rule); J09 budget; L01 `/export?format=go`; then a replay-mode G3 run once Codex has the recordings and the prompt fixes (a second live run needs the user's approval).
- [x] S09 done (RES-077). DEC-057 logged (bonus phase, review checklist).
- [x] **J09 budget** done (RES-078); A09 ticked. **L01 + Q04** done (RES-079).
- [x] Edge-case audit (`docs/EDGE_CASE_AUDIT.md`); risk rows done (RES-080): ERR-048 and ERR-049 fixed.
- [x] DEC-058 code + contract done; X06 script (RES-082): 3 of 4 cases pass.
- [x] **Refund setup approved and applied (RES-084, DEC-059):** e2e_cases.sh 4 passed, 0 failed; check_isolation 15/0; e2e_reproduce MATCHED; e2e_trial (replay) COMPLETED.
- [x] **Tests column (RES-086):** X03, X05, X08 done; X04 `[~]`; X06 `[~]`. ERR-051, ERR-052, ERR-053 fixed. Codex merged (C23, C22), agents 91 passed.
- [x] **route_setup (DEC-060, RES-087):** contract 80 passed; trial sends route_setup from the manifest; stack rebuilt, e2e_cases 4/0.
- [x] **Live run 3 (RES-088):** UNRESOLVED, 3 Defense patches rejected (ERR-054); the Prosecutor was not reached. Codex C24 to C28 merged (`6bd3893`): frontend 84 passed, agents 91, mcp 4, node 2, python 2.
- [x] **Codex C29 merged (3e11950):** defense/v2 prompt + service-side search check, agents 98 passed.
- [x] **Live run 4 (RES-089):** GUILTY on the fake fix, ERR-050 and ERR-054 fixed; attempt 2 refused for time (ERR-055). Codex title fix merged (`83f9cb6`).
- [x] **Cap raised to 12 min (DEC-061, user 2026-11-30, ERR-055):** worker, `trial.New` and `.env.example` default 720 s; trial fixture pins 480 s. Test first (red then green); gofmt, vet, build clean. Trial package 225 passed, 0 failed. Full backend: 34 packages ok, 1 failed (`replayengine` compile-error test, ERR-056: host shell builds with BuildKit; passes with `DOCKER_BUILDKIT=0`, unrelated to the cap). Worker rebuilt; check_isolation 15 passed, 0 failed; e2e_reproduce COMPLETED / MATCHED.
- [x] **ERR-056 fixed** (`6b2aef0`, user approved): every `docker build` uses the classic builder; sandbox, replayengine, caserun ok.
- [x] **DEC-062 per-role LLM mode** (user approved): `LLM_MODE_<ROLE>` in the worker, compose and `.env.example`; tests first (worker 4 cases + 28 bad values, trial 4 cases); cmd/worker, trial, stages ok; check_isolation 15/0; e2e_reproduce COMPLETED / MATCHED.
- [x] Codex prompts C30 (real-data UI check) and C31 (recordings audit) in docs/CODEX_TASKS.md (`3196291`); the user sends them.
- [x] **Live run 5 (RES-090):** Detective replayed (H2, H3 EXPERIMENTALLY_SUPPORTED), live Defense APPLIED; the Prosecutor spent its allowance of 6 and the investigation ended FAILED. Defense candidate `2c119f4a…` copied to `%TEMP%\tm_live_recordings_inv_5bcd16fe22e9e170\`.
- [x] **ERR-057 fixed** (`ea80c11`): a spent allowance is a budget stop (UNRESOLVED), not a retried error. Codex C32 (per-request gateway log) written.
- [x] **L02 backend (RES-091, DEC-063):** contract `cfa592d`, migration 0005, `internal/demo`, router, handlers, bootstrap guest token, env. demo 12 passed, httpapi demo 7, cmd/api config test; full backend 35 ok + replayengine alone 37 passed (ERR-058 timeout under load); deploy checks green. Codex C33 written (docket on the real endpoint).
- [x] **Codex C30 to C32 merged** (RES-092, `099b3a9`): agents 98/0, frontend 86/0; agents and frontend containers rebuilt, e2e_reproduce COMPLETED.
- [x] **Live run 6 (RES-093):** Defense APPLIED again; Prosecutor `PROVIDER_TIMEOUT` (Groq 400s + 429 waits up to 42 s vs the 60 s deadline); FAILED. ERR-059, ERR-060 logged; Codex C34 written.
- [x] **DEC-064:** free tier stays (8,000 tokens per minute); agent deadline 60 to 120 s, test first; cmd/worker, stages, agentclient ok; worker rebuilt, e2e_reproduce COMPLETED.
- [x] **Codex C33, C34 merged** (RES-094, `5c20fff`): agents 106/0, frontend 108/0. ERR-060 fixed.
- [x] **Live run 7 (RES-095): GUILTY on the fake fix, then PROVEN**, `inv_4f76db91a9ecf97c`, 6 min 20 s, 8 of 12 provider requests. ERR-055 and ERR-059 verified fixed. Candidates in `%TEMP%\tm_live_recordings_inv_4f76db91a9ecf97c\`; Codex C35 stores them.
- [x] **Codex C35 merged** (`efe2cb9`). Worker compose defaults now detective/v2, defense/v2, prosecutor/v3 (DEC-065).
- [x] **G3 PASSED (RES-096):** `bash tests/deploy/g3_demo.sh 3` → 3 of 3, replay, no key, about 5.5 min per run. Ticked G3, L04, X06, D09. Codex C36 (counterfactual candidate column) written.
- [x] **Kiro v1 rows (RES-097, `2fa6798`):** D08, R07 ticked; X04 S08, S10, S24, S28 done (2 real fixes: reaper roles, causal confidence before a verdict). X04 left: S11 (one test across both processes), S20 (Codex C37).
- [x] **S11 (RES-098)** across both processes; **U07** ticked after C36 merge (`3092ae3`); KIRO_LOG session 11 entry.
- [x] **Codex C37 merged** (`973d51f`, frontend 111/0): X04 ticked. **Claude Code CC1 to CC3 merged** (RES-099): X07 ticked; L03 x86 verified. ERR-061 fixed (`--force-rm`), ERR-062 logged, DEC-059 deduplicated.
- [x] **v1 complete (user, 2026-12-01).** Bonus split DEC-067: Kiro P2-01, P2-08, P2-28, P2-09; Claude Code CB1 P2-03, CB2 P2-07, CB3 P2-05; Codex C38 (close P2-02, P2-17). Migrations reserved 0006 to 0010. Merge rule: `g3_demo.sh 3` after each merge.
- [x] **DEC-068 (user):** bonus by whole feature areas, most important first. Kiro: access control (P2-21), per-tenant fairness (P2-23), then branching timelines (P2-01, contract already on main). Claude Code: GitHub integration (P2-15 + P2-04), bisect (P2-03), jury (P2-05). Codex: C38 only.
- [x] **P2-21 access control done** (RES-100). Codex C38 and Claude Code CB1 merged. DEC-069 (median estimate) fixed ERR-063; G3 3 of 3 on the merged main.
- [x] **P2-23 done** (RES-101, `0772df2`): fair claims, per-organization limits, several claim loops; G3 3 of 3. **Cleanup done** (user OK, ERR-064).
- [~] **P2-01 branching timelines (Kiro, resumed; contract `78fe41b` on main, migration 0010).** Next steps, each test first: migration `branches`; `internal/branch` + a `branch` job stage (COMMIT on another commit, refused when migrations differ; REQUEST_OVERRIDE through `experiment.ParseOverride`); compare with the strict signature (SAME_FAILURE / FAILURE_GONE / DIFFERENT_FAILURE); handlers (start_investigation to create, view to list; 404 across organizations; at most 5 per investigation); UI `frontend/src/features/branches/`; `g3_demo.sh 3`.- **Claude Code next:** CB2 (P2-03 bisect) when the user says go. **Codex:** idle (no tasks, by the user's choice).
- **Waiting on the user:** OK to remove this project's 16 leftover containers and 2 networks (ERR-061)? J10 golden case: keep as is? OK to register the MCP server in .kiro/settings/mcp.json (P2-02)?
- [ ] **Claude Code follow-up:** reword the README line on which runs' recordings drive the demo (Detective from RES-085).
- [ ] **Bonus (DEC-057) starts only when v1 is complete on Kiro's and Codex's side** (user, 2026-12-01). Claude Code is back on the morning of Dec 1.
- [ ] **Next:** ERR-047 / DEC-058 (refund setup steps: contract `service.schema.json` routes[].setup → `project.Route` → collector prepends SYNTHETIC steps → payment-service.yaml declares pay + full refund for the refund route; tests first), then X06 script for the 4 demo cases (`tests/deploy/e2e_cases.sh`), then the second live Groq run on the refund case after Codex's RES-075 prompt lands, then G3 (3× in a row). Audit steps 2 to 5 after G3 unless the user says otherwise.
  1. `agentclient`: `Call.MaxProviderRequests` (sent as `meta.max_provider_requests`, omitted at 0); `Response.ProviderRequests` (nil when absent). Neither enters the replay or idempotency key.
  2. Migration 0003: `budget_reservations.resource` allows `provider_requests`.
  3. New package `internal/budget`: `Reserve` (advisory lock per scope+resource, lease predicate on the job row, sum of non-released + amount ≤ cap, stable ID per key so a retry reuses its row), `Charge` (state used, amount = max(1, used)), `Uncertain` (keeps the whole amount), `Release`. `ErrBudget` names the resource. Tests: concurrency (20 goroutines never exceed the cap), stale token and expired lease refused, retry reuses, refund.
  4. Wire: Detective (stages.Analyze), Defense, Prosecutor reserve min(6, remaining) of 12 `provider_requests`; exhausted → UNRESOLVED (budget). Defense reserves `patch_attempts` 1 of `max_patch_attempts`.
  5. Full backend suite, deploy checks, then ROADMAP J09/A09.

**Session 9 (2026-11-27), Kiro on main (DEC-050: Kiro takes over Claude Code's paths):**
- [x] Rule 0: every `.md` file read.
- [x] RES-064 committed (`98ab7db`). `slot.go` and `cmd/worker/main.go` have no diff against HEAD (the IDE report was stale). `agent_io.py` differs only in line endings; left alone.
- [x] DEC-050 in SYSTEMS.md; docs/WORK_SPLIT.md "Update (DEC-050)"; KIRO_LOG entry.
- [x] ERR-039: the user started Docker Desktop (server 29.2.1). Ports checked: 55432 → tm/timemachine, 55433 → sandbox/sandbox.
- [x] Leftovers of attempt 20 removed: 4 containers and 2 networks of `job_8ba3ffc400000013_s{1,2}r2-g1` (sandbox-db detached from those two networks first), databases and roles `run_job_8ba3ffc400000013_s{1,2}r2_g1` and `run_pool1b647519n1299..1303_g0`. Left on purpose (not in the patterns): `run_g2_f6e7d638_g1`, `run_odb669af6_pool3f51d312n1..5_g0` and their roles, role `run_odb669af6_pool920423d0n3_g0`.
- [x] S09 measurement n = 20 done (RES-065): p50 89.28 s, p95 157.05 s, min 84.64 s, max 221.58 s. S09 stays `[~]`: §35.2 rule 5 (estimate before an attempt) is not built.
- [x] Stack rebuilt, deploy checks green (RES-066): check_isolation 15 passed, 0 failed; e2e_reproduce COMPLETED / MATCHED.
- [x] Task 4 done (RES-067): 480 s default cap, no ignored JSON errors or panic in trial, the whole stored verdict validated (`judge.MarshalStored`). judge 79/206, patch 26/101, trial 66/112; full backend 29 packages ok.
- [ ] **Next:** J03 rows first (`sandbox_runs` CANDIDATE + `test_executions` with per-run duration, spec task 5.5), because §35.2 rule 5 estimates an attempt "from this investigation's own measured runs" and needs those rows. Then S09 rule 5 (estimate before an attempt, §35.8 test), J10 `repeat_policy`, A09 contract, Q04 `/results` `/trial` `/patches`.
- Waiting on the user: "merge Codex" (C15 done on its branch, `c887f7c`). Leftover `g2_f6e7d638` (from 18:16, session 8) not removed: outside the patterns.
- [x] DEC-051 logged (Codex owns all of `frontend/` except generated types; Claude Code unavailable, Kiro reviews and merges). Prompts C15–C22 saved in docs/CODEX_TASKS.md.
- [x] A09 contract on main (RES-068, DEC-052): **Codex C16 can start** after `git merge main`.
- [x] J03 rows (RES-069): CANDIDATE `sandbox_runs` + `test_executions` per run, `judge.Result.Runs`. ERR-040 fixed (isolation test race), ERR-041 open (OOM test timed out under load; evidence for ERR-037).
- [x] Codex's branch reviewed and merged (RES-070, `08aea4c`); DEC-053: Kiro merges Codex after its own review. `check.sh` on main 76 passed, 0 failed. Finding sent to Codex: the courtroom's event field names.
- [x] Codex merge 2 (RES-071, `074b81c`): C16, C19, C20, C21. check.sh 80/0, vitest 48/0.
- [x] **Q04 three endpoints (RES-072):** `/results` (fixture digest, steps, row changes, mock counts; holdouts sealed), `/trial`, `/patches`. ERR-044 fixed. DEC-054: all P2 in scope after v1.
- [ ] **Next:** S09 rule 5, J10 `repeat_policy`, ERR-037 proposal, J09, then L01 (`/export?format=go`).
- [ ] Previously blocked (ERR-039), done. Steps kept for reference:
  1. Check ports (ERR-016): 55432 → tm/timemachine, 55433 → sandbox/sandbox.
  2. Clean the killed attempt 20 (look first, remove only): containers and networks with `job_` in the name; sandbox-db databases `run_job_%`, `run_pool%` or containing `_job_`, plus same-named roles. Never touch `time-machine-*` compose containers or docviewer.
  3. S09 acceptance in the foreground, nothing else running: `cd backend; $env:TM_MEASURE="20"; $env:TM_SANDBOX_DATABASE_URL="postgres://sandbox:sandbox@127.0.0.1:55433/sandbox?sslmode=disable"; go test -count=1 -v -run TestMeasureOneAttempt -timeout 90m ./internal/caserun/` → RES-065 (n, p50, p95 nearest rank, min, max, machine, date), design §35.2 "As built", ROADMAP S09.
  4. `bash scripts/build_images.sh`; `docker compose up -d --build --wait worker`; `bash tests/deploy/check_isolation.sh` (15/0); `bash tests/deploy/e2e_reproduce.sh` (COMPLETED / MATCHED).
- Next after that (code, test first): `trial.New` default cap 480 s (DEC-049); RES-063 Rule 6 findings (ignored JSON errors in env.go, verify.go, verdict.go; `panic` in `emptySetHash`); validate the whole stored verdict document (DEC-046); J03 remainder (`sandbox_runs` CANDIDATE + `test_executions` rows, spec task 5.5); J10 `repeat_policy` with `caserun.ShuffleSeed`; ERR-037 proposal (ask before changing the Judge's timeout rule); A09 contract; X06; L01; U04–U06.

**Session 8 (2026-11-27), Claude Code on main:**
- [x] Step 1: Kiro J05 merged (`9ba6511`), J05 ticked (RES-063). K-RES-008 and K-DEC-011 copied into SYSTEMS.md.
- [x] Step 2: RQ-12 (`7b6cbec`, DEC-046).
- [x] Step 3: K-DEC-011 accepted (DEC-047). **Tell Kiro:** RQ-12 is on main (validate the whole stored document); fix the ignored JSON errors and the `panic` in `emptySetHash` (RES-063 review).
- [~] Step 4: **S09** (`[~]` in ROADMAP). ERR-038 found the swap breaks the first request; the user chose **swap + quiet period (DEC-048)**. Plan, each step test first and committed:
  1. `cmd/runner`: `PUT /mock/case` (loopback control) replaces the plan and clears the recording; an invalid plan leaves no plan (fail closed).
  2. Contract: `service.schema.json` `database.idle_recheck_ms`; `project.Database.IdleRecheckMS`; payment-service.yaml declares 1000.
  3. `sandbox.Cloner.Swap(slot, fresh)`: terminate and drop the slot DB, rename the fresh clone, grant the slot role, drop the clone's role. Every failure is `ErrInfra`.
  4. `replayengine.Slot`: `OpenSlot` / `RunCase` / `Close`; the step loop is shared with `ReplayScenario`; per case: swap, mock reset, quiet period, steps, host report.
  5. `internal/caserun` (new): production `trial.CaseRunner`: 2 slots, 3 repeats (forward, reverse, seeded shuffle), AST check for stateful patches leading to restart per case (fresh `ReplayScenario` per run), returns `[]judge.Run`.
  6. §35.8 tests: A inserts, B sees the template; zero-gap swap judged normally (ERR-038); stateful patch runs restart mode; order-dependent candidate disagrees across repeats.
  7. RQ-8 wiring in `cmd/worker` + `TrialInstalled`; then measure one attempt n ≥ 20.
  - **Status (later in session 8):** steps 1–7 done. RQ-8 wired (`1c544c1`, TrialInstalled). Tuning: trash-rename swap plus early swap (`526a0d0`), one exec for request plus recording (`400f77c`). One attempt measured about 150 s, so the user chose an 8-minute cap (DEC-049, `94261df`). **n = 20 measurement running** (`TestMeasureOneAttempt`, `TM_MEASURE=20`). When it lands: RES-064 with p50/p95, tick S09, rebuild the compose worker (`docker compose up -d --build worker`) and re-run the deploy checks.
  - **A full trial cannot run in replay mode yet:** Defense and Prosecutor recordings are placeholders, so the first Defense call returns RECORDED_RESPONSE_UNAVAILABLE (fail closed). Needs a user-approved live run (captures D09 candidates through Codex C14) or recordings.
  - **Codex** has C14 (Detective re-key, live candidates), U07/U08/U10, the MCP server and the Python/Node SDKs on `feat/codex-agents`, **not merged** (review when the user says "merge Codex").
  - **Tell Kiro:** RQ-12 is on main; S09's runner is `caserun.New` (3 repeats, rotated order, `ShuffleSeed`, `Runner.Mode` for the report); J03's remaining part is persisting `sandbox_runs`/`test_executions` rows; change `trial.New`'s 300 s default to 480 (DEC-049); the RES-063 Rule 6 findings.
  - **Checkpoint (earlier):** steps 1–5 done and committed (`4c391a3` runner mock-case, `18c952b` idle_recheck_ms, `ad6bdb1` Cloner.Swap, `55b99a0` Slot, `6d61bba` caserun). `tm-runner` image rebuilt. Next: a caserun Docker test (real cases on c0 plus an order-dependent candidate that keeps state in /tmp, which the AST check cannot see), then step 7.
- ERR-037 (OPEN): a request timeout under full-suite load; it matters for S09 (K-DEC-004 makes a "healthy" timeout FAIL).

**Previous HANDOFF (written 2026-11-27, end of session 7):**

State:
- main is at the commit that added this note. Nothing is pushed (push only when the user asks).
- Codex C13 and Kiro K2–K5 are merged. The stack is in **replay** mode (`LLM_MODE=replay`, `LLM_MODEL=openai/gpt-oss-120b` on worker and agents).
- `agents/scripts/check.sh` on main: **1 failed, 71 passed by design**. The Detective recording still has the old key; it passes once Codex's C14 re-keys it to `f1ef0f69…`.
- The plan changed: DEC-045 (bonus in parallel, UI split, G3 hard stop). Owners per agent are in DEC-045 and docs/WORK_SPLIT.md.

Waiting from other agents:
- **Kiro J05 (trial loop)** is on `feat/kiro-patch-court-trial` at `cc6f890`, **not merged**.
  - Kiro reports judge 78/201, patch 26/101, trial 60/110 passed. It exposes `trial.New(Config)` and `Deps.Handler()`.
  - Wiring lines are in Kiro's K-RES-008.
  - **Do NOT set `TrialInstalled` before a `trial.CaseRunner` exists:** the verify job would fail permanently.
- **Codex C14:** re-key the Detective recording, and store live responses as `live-recorded` candidates (§32.6).

**Next steps for Claude Code, in order:**
1. **Merge Kiro J05.**
   - Review `main...feat/kiro-patch-court-trial` (ownership; the stage writes guard state and version; holdouts appear only as counts).
   - Run the judge, patch and trial tests and the full backend suite with both DBs.
   - Copy the K- entries with the scratchpad `copy_status.py`, or re-create the script if the scratchpad is gone.
   - Tick J05 if its Definition of Done is met.
2. **RQ-12 (contracts first):** add `scope` and `certificate` as optional top-level properties to `contracts/verdict.schema.json`, add negative and positive checks in `contracts/validate.py`, run `bash scripts/gen-contracts.sh`.
3. **K-DEC-011:** the Defense sees an EXPERIMENTALLY_SUPPORTED hypothesis as SUPPORTED, because the agent-io status enum lacks the value. Recommended answer: acceptable for v1, since the Defense is never an authority. Log a DEC and tell Kiro.
4. **S09 (DEC-038, design §35.2), including the production `trial.CaseRunner`:**
   - one sandbox per slot per repeat;
   - DB swap per case (fixed name; terminate, drop, rename a pool clone);
   - a readiness round trip;
   - restart-per-case fallback when a patch adds package-level state;
   - returns `[]judge.Run` with 3 repeats per case.
   - Tests in §35.8. Then measure one attempt, n ≥ 20.
5. **RQ-8:** wire the trial into `cmd/worker` with the runner, set `TrialInstalled`, and run the demo end to end in compose.
6. **A09 contract (DEC-041):** `meta.max_provider_requests`, `meta.provider_requests`, `PROVIDER_REQUEST_CAP_REACHED`. Regenerate, then hand to Codex (service) and Kiro (J09).
7. Then X06, L01, L02, X07. Bonus after the v1 path: P2-01, P2-03, P2-08, P2-28.

User blockers (remind the user): F03 (`kiro-cli login` + 4 `/spec new`), OD-03 VM hosting (L02), OD-01 license, ARM machine (L03), video (L05), repo public + submit (L06).

**Session 7 (2026-11-27), all committed:**
- [x] Codex C12 (Groq adapter) reviewed and merged; check.sh 66 passed, 0 failed (RES-058).
- [x] Kiro K5 reviewed read-only on `d821134`; **not merged**. K-DEC-009 is safe. The cap rule is answered by DEC-043 (branch-balanced), which Kiro still has to implement.
- [x] Design v3.2 (§35): numbers checked against measurements. DEC-038 to DEC-043; new roadmap rows S09, A09, J10.
- [x] DEC-042: exact-number digests (test-first). The Detective key is unchanged on re-capture.
- [x] ERR-035: SSE end race fixed with a deterministic seam test. Full backend: 24 packages ok.

**Done 2026-11-27 (RES-062):** C13 merged; the first valid live Detective answer (ERR-036 fixed); DEC-044 keys name the real model. **Waiting on Codex C14:** re-key the Detective recording to `f1ef0f69…` and store live responses (check.sh is 1 failed by design until then). Next for Claude Code: S09.

**Next for Claude Code, in order:**
1. S09 (DEC-038): sandbox reuse per repeat + DB swap, then measure one attempt n ≥ 20. This is the demo's time budget.
2. A09 contract part (DEC-041): `max_provider_requests` / `provider_requests` / `PROVIDER_REQUEST_CAP_REACHED` in `contracts/agent-io.schema.json`, regenerate, then hand to Codex.
3. First real Groq call done (RES-060): it fails closed with `SCHEMA_INVALID_AFTER_RETRY` because the prompts never send the response schema (ERR-036, Codex C13). Before recording D09, pass `LLM_MODEL` to the worker so live keys name the real model (RES-060 open finding).
4. (Done 2026-11-27, RES-061: Kiro K2–K5 merged; J01, J02, J04, X01 ticked.) RQ-8 still waits for Kiro's trial loop (`trial.Handler`/`Deps`, J05).

**State at handoff (2026-11-26, end of session 6).** Three agents; ownership in [docs/WORK_SPLIT.md](docs/WORK_SPLIT.md). Nothing is pushed (push only when the user asks).
- **Claude Code (main):** session 6 done; nothing in flight. Commits `015eb8a`..HEAD. See RES-053 to RES-055, ERR-030 to ERR-034, DEC-032 to DEC-036.
- **Codex** (`../time-machine-codex`, `feat/codex-agents`): C1–C11 merged into main (RES-053, RES-056). Idle. check.sh 51 passed. Its done list from session 6:
  - drop the `P<n>`→`PT<n>` shim (DEC-033);
  - return `IDEMPOTENCY_KEY_REUSED`;
  - rename its detective recording to `sha256:3ee4eb29d8775e9949de5b1d5ea348d7dc581fc80f2020011b38e37c01ab026f`, citing the real evidence IDs (E001 to E005).
  - All three done in C11; the detective is now served from its recording in compose (RES-056).
- **Kiro** (`../time-machine-kiro`, `feat/kiro-patch-court-trial`): K2 + K3 done on its branch (Judge, 61/61 tests, commit `a2e048a`), **not merged**. Doing the coverage task (spec task 2b). K4 is unblocked now that RQ-4 is on main, but Kiro must merge `main` into its branch first. **Never touch its worktree.**

**Session 6 (all committed):**
- [x] Codex merged after review; check.sh re-run; C- entries copied; A01–A04, A06, A07 ticked; A05, A08 `[~]` until C11 (RES-053).
- [x] RQ-10: replay key covers the request fields (ERR-030, DEC-032).
- [x] Contract: `IDEMPOTENCY_KEY_REUSED`, required `contract_rule` on Prosecutor cases, `prompt_version` pattern `<role>/v<n>` (DEC-033). This fixes ERR-031, worker `detective-v1` vs agent `detective/v1`. Codegen now uses `--field-constraints` (ERR-032).
- [x] Compose `agents` service, repo-root build context, no profile (RES-054). Detective evidence made stable across investigations (ERR-033). Real detective key in `agents/recordings/required-keys.txt`; capture with `bash tests/deploy/capture_replay_keys.sh`.
- [x] Kiro RQ-4 `repository.Tree`, RQ-1 exported `Deps.Scenario`/`Deps.MockPlan`, RQ-2 gateway fixture linked as SYNTHETIC (DEC-034), RQ-11 guard hook (DEC-035), app-event shape for the Judge (DEC-036, answers K-DEC-005). RES-055.
- [x] Pre-existing Windows flake in artifact publish fixed (ERR-034).
- [ ] **RQ-8 blocked:** register `trial.Handler()` under `stages.JobTrial`, set `TrialInstalled`, construct `trial.Deps` in `cmd/worker`. Needs Kiro's `internal/trial` package (spec task 7), which doesn't exist yet.

**Next steps for Claude Code, in order:**
1. When the user says "merge Kiro": review `main...feat/kiro-patch-court-trial`, run `go test ./internal/judge/`, copy K- entries into SYSTEMS.md, tick X01/J04 only where the Definition of Done is met. Review closely:
   - the Judge ignores a caller's `Policy.RequiredChecks`;
   - the idempotency predicates compare customer, amount, currency and installments (check against `contracts/business/`);
   - `hasPanicEvent` follows DEC-036.
2. (Done 2026-11-27, RES-056: C11 merged, detective replays in compose.) Next for Codex: nothing until the trial makes Defense/Prosecutor calls, or D09 once OD-02 is decided.
3. RQ-8 once Kiro's trial package exists. Then Defense/Prosecutor replay keys into `required-keys.txt`.
4. R07 fresh-install check: run the agents service and the analyze stage in `tests/deploy/fresh_install.sh`, and expect the same detective key.
5. Lower priority Kiro requests: RQ-3 (typed compile error from `EnsureImage`), RQ-5, RQ-6, RQ-7.
- Blocked on the user: D09 (OD-02 LLM provider), L02 (OD-03 VM), L03 on an ARM machine, and whether a Kiro spec written without `/spec new` is acceptable for F03.

## Next up (design §34.10 order)

1. **Kiro:** K1–K10 (J04, J01, J02, J03, J09, A01/A02/A08, U04).
2. **Claude Code, next batch (proposed):** wire Kiro's trial into the worker once K3 to K7 land, then J07 counterfactual, J08 ledger and certificate, L01 regression export, D08 injection trial, I09 ingest measurement. Earlier list (mostly done):
   - R07 fixed seed IDs + content-keyed cache
   - F-6 timing wins: parallel container start, cleanup off the critical path
   - the worker loop: manifest stage, then WAITING_FOR_CONTEXT, the cancel finisher and replay results, with J05 hooks for Kiro
   - D09
   - L08 socket proxy + L02 hosting
   - R03 OOM chaos check, Q04/Q05 remaining API + SSE, D08 injection trial
3. **Merge Kiro** when the user says so (docs/WORK_SPLIT.md).

## Blockers / waiting on the user

- **F03:** run the 4 `/spec new` commands in kiro-cli; `/hooks` to confirm the hooks.
- **kiro-cli:** installed and working (3.5.0); `kiro-cli whoami` says **Not logged in**. The user must run `kiro-cli login` (opens a browser).
- **GitHub:** pushed to **github.com/kumarabhik/time-machine** (PRIVATE, `main`, first commit `a82dc49`, 2026-11-26). Make it public before submission.
- **OD-01** license · **OD-02** LLM provider (Day 5).

## How to run things (handoff)

- **Databases:** `docker compose up -d --wait tm-db sandbox-db` (55432 / 55433). After any Docker restart, check that each port reaches the right server (ERR-016). Never touch docviewer (5432/8080/5173).
- **All backend tests:** `cd backend && TM_TEST_DATABASE_URL="postgres://tm:tm@127.0.0.1:55432/timemachine?sslmode=disable" TM_SANDBOX_DATABASE_URL="postgres://sandbox:sandbox@127.0.0.1:55433/sandbox?sslmode=disable" go test ./...` (17 packages)
- **Timing measurement:** add `TM_MEASURE=10` to the replayengine test command with `-run MeasureReplayTiming -timeout 30m`
- **Race detector (Linux):** see RES-027 (golang:1.26-bookworm container, mod cache mounted, `GOPROXY=off`)
- **Contracts:** `bash scripts/gen-contracts.sh` (33 checks + regenerate Go/TS/Python)
- **Demo history:** `uv run --no-project python -I scripts/build_demo_history.py --verify`, then `uv run --no-project python -I scripts/sync_fixture_shas.py` (SHAs change whenever demo code or the vendored SDK changes). Current: c0 08aef5c · c1 f7f87e9 · c2 13503dd · c3 6416d3f
- **Template DB:** `bash scripts/build_fixture_template.sh`
- **Chaos / G1:** `bash tests/chaos/run_chaos.sh` (6/6)
- **Images:** `bash scripts/build_images.sh` (tm-warden, tm-runtime, tm-runner; rerun after changing `cmd/runner`)
- **G2 / sandbox:** `cd backend && TM_SANDBOX_DATABASE_URL="postgres://sandbox:sandbox@127.0.0.1:55433/sandbox?sslmode=disable" go test ./internal/replayengine/` (6 Docker tests; ~30 s warm)
- **Frontend:** `npm run typecheck && npm run lint`, then the tests from an uppercase-drive path (ERR-029): PowerShell `Set-Location C:\Users\kumar\Downloads\XOXO\time-machine\frontend; npx vitest run` (29 passing). Never run Prettier (not configured).
- **Never** pass code with backticks through `bash -c`/`python -c` (ERR-014, ERR-023): use script files or the edit tool.

## Session handoff notes

- Day 1: F01 F02 F06 F07 D01 D02. Day 2 run: D03–D07, I01–I03, I05, I06, S05.
- Day 3 run: T01 I04 U01 F04.
- Session 2: R04 R05 M02 M03 U02 U03; review written (`docs/reviews/2026-11-25-judge-panel-review.md`).
- Session 3:
  - Docker recovered; ports were cross-wired, fixed by recreating the containers (ERR-016).
  - All DB suites pass; **G1 passed**.
  - Applied the review: F-1, F-2, F-3, F-5, F-11 fixed with tests; F-9/F-14 contract changes; plain-English copy; design v3.1 §34; README pitch; 9 new roadmap items.
- Session 4: S01 S02 S03 S06 R01 R06 → **G2 passed** (RES-022, ERR-024, ERR-025, DEC-023). M01 done (RES-023).
- Session 5:
  - Work split with Kiro (DEC-024; docs/WORK_SPLIT.md, docs/KIRO_TASKS.md; worktree ../time-machine-kiro).
  - Built R02, S04, R03, S07, S08, M04, M05, T04, M06, Q03 (RES-024 to RES-033, DEC-025, DEC-026, ERR-026).
  - Measured warm replay p50 6.96 s (n=10).
  - Batch 2: S08b, R07 (Go), W1 to W4 worker + stages, Q04 reads, Q05 SSE, R03b OOM, L08 proxy + F08 compose (RES-034 to RES-043, DEC-027, DEC-028, ERR-027, ERR-028).
  - Batch 3: M1 to M10 (RES-044 to RES-052). Fresh install: `bash tests/deploy/fresh_install.sh`.
  - Compose stack: `docker compose up -d`, then `bash tests/deploy/check_isolation.sh` (15/15) and `bash tests/deploy/e2e_reproduce.sh` (COMPLETED / MATCHED).
- Session 6: Codex merged (RES-053); RQ-10 + contract DEC-033; compose agents + first real replay key (RES-054); Kiro RQ-1/2/4/11 + DEC-036 (RES-055); ERR-030 to ERR-034.
  - Agents: `bash agents/scripts/check.sh` (from any folder). Replay keys the worker really sends: `bash tests/deploy/capture_replay_keys.sh` (needs the compose stack incl. `agents`).
  - Guard hook tests: `bash tests/security/guard_protected_test.sh` (15 cases).
