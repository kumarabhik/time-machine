# Work split: Kiro, Codex and Claude Code

Decided by the user on 2026-11-26:
- DEC-024 split the work between Kiro and Claude Code.
- DEC-029 adds Codex as a third agent.

This file says who owns what, so the three agents never edit the same file.

## The rule

**Every path has exactly one owner. An agent only creates, edits or deletes files it owns.** If it needs a change in a file it doesn't own, it writes a request in its own status file and the owner makes the change.

## Where each agent works

| | Kiro | Codex | Claude Code |
|---|---|---|---|
| Folder | `../time-machine-kiro` (git worktree) | `../time-machine-codex` (git worktree) | `time-machine/` (main checkout) |
| Branch | `feat/kiro-patch-court-trial` | `feat/codex-agents` | `main` |
| Prompts | [KIRO_TASKS.md](KIRO_TASKS.md) | [CODEX_TASKS.md](CODEX_TASKS.md) | WHAT_AM_I_DOING_NOW.md |
| Status file | `docs/KIRO_STATUS.md` (`K-` IDs) | `docs/CODEX_STATUS.md` (`C-` IDs) | SYSTEMS.md |

- Claude Code merges the other two branches into `main` when the user asks.
- Kiro and Codex never merge, rebase or push to `main`.
- Separate worktrees mean no agent's `git add` can pick up another's half-finished files.

## Who owns which paths

### Kiro owns (design §34.3: spec `patch-court-trial`, the Judge path)

| Path | Roadmap items |
|---|---|
| `.kiro/specs/patch-court-trial/`, `.kiro/specs/courtroom-ui/` | F03 |
| `backend/internal/judge/` (new), including the golden table tests transcribed from design §32.10 and §33.19 | J04, X01 |
| `backend/internal/patch/` (new) | J01 |
| `backend/internal/trial/` (new) | J02 now; J03, J05, J09 later |
| `frontend/src/features/courtroom/`, `frontend/src/features/verdict/` (new; scheduled later) | U04, U06, U10 |
| `docs/KIRO_LOG.md`, `docs/KIRO_STATUS.md` | F05 |

### Codex owns (the Python agent service)

| Path | Roadmap items |
|---|---|
| `agents/`, except `agents/src/agents/contracts_gen/` (generated from `contracts/` by Claude Code) | A01–A08, the agent half of R07 |
| `docs/CODEX_STATUS.md` | — |

### Claude Code owns everything else, in particular

| Path | Roadmap items |
|---|---|
| `backend/internal/sandbox/`, `replayengine/`, `runnerapi/`, `inspector/`, `mockrec/`, `backend/cmd/runner/` | S, R items |
| `backend/internal/collector/`, `manifest/`, `investigation/`, `queue/`, `worker/`, `stages/`, `httpapi/`, `api/`, `timeline/`, `incident/`, `agentkey/`, `dockerproxy/` | M, Q, W items |
| `backend/internal/agentclient/`, `experiment/`, `ledger/` (new) | Go side of agents, J06, J07, J08 |
| `contracts/` (shared interface; see below) and every generated client (`agents/src/agents/contracts_gen/` included) | — |
| `infrastructure/`, `docker-compose.yml`, `scripts/`, `demo/`, `tests/deploy/` | F08, L03, L08, D08 |
| `frontend/` outside Kiro's two folders | U09 |
| `ROADMAP.md`, `SYSTEMS.md`, `WHAT_AM_I_DOING_NOW.md`, `README.md`, the design doc, `docs/WORK_SPLIT.md` | tracking |

`go.mod`, `go.sum` and `frontend/package.json` belong to Claude Code. Kiro asks for a new dependency through its status file. Codex owns `agents/pyproject.toml` and `agents/uv.lock`. No agent may edit protected files (AGENTS.md Rule 5.4, Rule 7.2). `tests/golden/` stays human-owned: Kiro's `protected-guard` hook blocks it.

## The interface between the two halves

The Judge (Kiro) reads what the trusted observers (Claude Code) measure. The two halves only meet through these Go types and the files in `contracts/`:

All of these are built and tested (SYSTEMS.md RES-022 to RES-033).

| Producer (Claude Code) | Go API | Consumer (Kiro) |
|---|---|---|
| Replay engine | `(*replayengine.Engine).ReplayScenario(...) → ScenarioOutcome`, and `Replay(...) → Outcome` for one request. Pass `Scenario.Investigation` for admission, and `Scenario.Mocks` for strict mocks | Trial (J03, J05) |
| Strict signature | `ScenarioOutcome.Signature` (taken at the failing step); `replay.Match(expected, observed)` returns MATCHED, MISMATCHED or AMBIGUOUS | Judge: reproduction status |
| HTTP runner | `StepOutcome.Observation` (`runnerapi.Observation`: transport, status, body, latency) | Judge: allowed status, error code, no panic |
| DB row inspector | `StepOutcome.DB` (`*replayengine.DBObservation{Before, After inspector.Snapshot; Diff inspector.Diff}`). Use `Diff.Table(name).Unchanged()`, `.Inserted/.Updated/.Deleted`, `ColumnChange.IntDelta()` | Judge: `row_effects`, invariants (ledger balanced, no negative balance) |
| Mock recorder | `StepOutcome.Mocks` (this step) and `ScenarioOutcome.Mocks` (the whole scenario), both `*mockrec.Recording`. `Counts["payment_gateway.refund"]`, `OK()` (no unexpected or unconsumed call) | Judge: `outbound_calls` |
| Host monitor | `ScenarioOutcome.Host` (`sandbox.HostReport`: OOM, exit code, peaks, `Samples`). `Samples == 0` means resource checks are MISSING | Judge: infra status |
| Contract scope | `ScenarioOutcome.Last()` is the step expectations apply to. `Incomplete != ""` means MISSING evidence | Judge |
| Admission | `sandbox.Admission`. `sandbox.ErrAdmission` is a budget stop, never evidence against a patch | J09 budget |
| Evidence ledger (J08) | `ledger.Append(ctx, tx, investigationID, ledger.Entry{Source, Expected, Observed, RunID, Digest, Result})` inside the stage's completion transaction. Results are PASS, FAIL, MISSING, ERROR or INFO. The stages already record provenance, baseline, hypotheses, experiments and the counterfactual | Trial: candidate patch, adversarial and holdout checks, final verification |
| Report / certificate (J08) | `GET /report` and `/certificate.pdf` read `verdicts.document->'certificate'` (verdict.schema.json Certificate) and `->'scope'` | The Judge writes both keys into its verdict document |
| Causal experiments (J06) | `hypotheses.status = EXPERIMENTALLY_SUPPORTED`, plus CAUSAL_EXPERIMENT sandbox runs (DEC-030) | Judge: causal confidence, MITIGATED vs PROVEN |
| Counterfactual (J07) | PREVIOUS_COMMIT sandbox run, and a `replay_result` event with `result` set to one of `stages.Previous*` | Judge and UI: the three timelines |
| Lifecycle | `investigation.Start`, `investigation.Cancel`, `(*investigation.Starter).SubmitContext`, `investigation.Transition` | Trial loop (J05) |
| Manifest | `contracts/manifest.schema.json`, `collector.Build`, `collector.Store` | Trial |

**Where the trial plugs in (W1–W4, RES-036–039):**
- The worker (`internal/worker`) runs stages from the job queue.
- After a MATCHED baseline in `reproduce_and_repair` mode, the reproduce stage (`internal/stages/reproduce.go`) moves the investigation to ANALYZING.
- When Kiro's trial package is ready, Claude Code adds the `trial` job to that transition and registers Kiro's handler in `stages.Deps.Handlers()`. The handler has the `worker.Handler` shape: it returns a `worker.Result` whose `Write` runs inside the completion transaction, uses `investigation.Move` for transitions, and uses `investigation.AppendEvent` for progress.
- Kiro does not edit `internal/stages` or `internal/worker`.

Errors that mean "infrastructure, no verdict": `sandbox.ErrInfra`, `inspector.ErrInspect`, `inspector.ErrIncomparable`.

- Kiro imports these packages and never edits them. If the Judge needs a field that doesn't exist, Kiro writes a request in `docs/KIRO_STATUS.md` under "Requests to Claude Code".
- **`contracts/` changes:** only Claude Code edits `contracts/`. Each change is logged as a `DEC-###` and both sides regenerate their clients.

## Tracking files

- Kiro and Codex do **not** edit `ROADMAP.md`, `SYSTEMS.md` or `WHAT_AM_I_DOING_NOW.md`. On its own branch, two edits to the same append-only sections would conflict on every merge.
- Kiro records its progress, errors and decisions in `docs/KIRO_STATUS.md` with IDs `K-ERR-###`, `K-RES-###` and `K-DEC-###`, and its Kiro feature use in `docs/KIRO_LOG.md`.
- When Claude Code merges Kiro's branch, it copies those entries into `SYSTEMS.md`, keeps the `K-` IDs, and ticks the ROADMAP boxes.
- Commits for Kiro's spec work carry the trailer `Kiro-Spec: <spec>/<task-n>`. Spec files are committed **before** the code they drive (design §34.3). Claude Code's commits never carry that trailer.

## The agent service boundary (Codex ↔ Claude Code)

- **Contract:** `contracts/agent-io.schema.json`, served as `POST /agents/{role}` on port 18090.
  - Requests carry `meta.replay_key`, which the worker computes with `internal/agentkey`; the agent service only looks it up, and never recomputes or loosens it.
  - Requests also carry `idempotency_key` and `deadline_ms`.
- **Who calls whom:** Claude Code's `internal/agentclient` is the only caller. Codex's tests call the service directly.
- **Contract changes:** if Codex needs a field, it writes a request in `docs/CODEX_STATUS.md`. Claude Code changes `contracts/`, regenerates `contracts_gen`, and logs a `DEC-###`.

## Update 2026-11-27 (DEC-045): bonus in parallel, UI split

- **Codex** additionally owns the courtroom UI screens **U07** (counterfactual 3-timeline), **U08** (theme, a11y, reduced motion, provenance labels) and **U10** (plain-English verdict wiring) under `frontend/`, in files it creates for them. Kiro keeps U04, U05 and U06. Shared files (router, generated API types) are edited by the owner of the screen being added, one at a time; contract and API type changes stay with Claude Code.
- **Codex** owns a new top-level `mcp/` folder for P2-02 (Time Machine MCP server, Node/TS). It talks to the API only.
- **Claude Code** builds the production `trial.CaseRunner` as part of S09. Kiro's J03 adds repeats and the rotated order on top of it.
- Bonus order per agent and the G3 hard stop: see DEC-045 in SYSTEMS.md.

## Update 2026-11-27 (DEC-050): Kiro takes over Claude Code's paths

Decided by the user. This section overrides the tables above where they disagree.

| | Kiro | Codex | Claude Code |
|---|---|---|---|
| Folder | `time-machine/` (main checkout) | `../time-machine-codex` (git worktree) | idle |
| Branch | `main` | `feat/codex-agents` | — |
| Status file | SYSTEMS.md (normal `RES-`, `ERR-`, `DEC-` IDs) and `docs/KIRO_LOG.md` | `docs/CODEX_STATUS.md` (`C-` IDs) | — |

- **Kiro owns** everything Claude Code owned (the "Claude Code owns everything else" table, `contracts/` and every generated client, the tracking files, `README.md`, the design doc and this file), plus its own earlier paths (`judge/`, `patch/`, `trial/`, its spec, courtroom U04 to U06).
- **Codex is unchanged:** `agents/` except `agents/src/agents/contracts_gen/`, `mcp/`, `sdk/python/`, `sdk/node/`, UI U07, U08, U10, and `docs/CODEX_STATUS.md`. Kiro never edits those paths.
- **Claude Code** is called only for reviews or merges when the user asks.
- **Merges:** Kiro merges Codex's branch only when the user asks, after a review, and copies the `C-` entries into SYSTEMS.md as before.
- **Contract changes:** Kiro changes `contracts/`, runs `bash scripts/gen-contracts.sh`, logs a `DEC-###`, and tells Codex through the user.
- **Trailers:** `Kiro-Spec:` only on commits driven by a spec task. Platform work taken over from Claude Code carries none.

## Update 2026-11-27 (DEC-051): Codex owns the courtroom UI; Claude Code unavailable

- **Codex** owns all of `frontend/` (U04 courtroom, U05 split timeline, U06 verdict and certificate, plus U07, U08, U10), except the generated `frontend/src/api/schema.d.ts`.
- **Kiro** edits nothing under `frontend/` except regenerating `schema.d.ts` from `contracts/openapi.yaml`. API fields and endpoints the screens need are requests in `docs/CODEX_STATUS.md`.
- **Claude Code** is unavailable (usage limit). Kiro reviews and merges `feat/codex-agents` when the user says "merge Codex".
- Codex's prompts: docs/CODEX_TASKS.md, section "C15 to C22".

## Update 2026-11-28 (DEC-053): Kiro merges Codex after its own review

The user no longer needs to say "merge Codex". Kiro merges `feat/codex-agents` into `main` when all five review steps pass:

1. **Ownership:** every changed path is Codex's. A path outside it is logged as an ERR, and main's version wins.
2. **Behavior:** the diff respects the design rules (fail closed, provenance labels, holdouts as counts, replay keys never computed or loosened, no hardcoded success).
3. **Checks on the merged tree before the merge commit:** `agents/scripts/check.sh`; frontend typecheck, lint and vitest; mcp and sdk tests; the backend when something it uses changed. Exact counts in the merge commit and a RES.
   - **3b (ERR-043):** when `frontend/` changed, rebuild the compose frontend (`docker compose up -d --build --wait frontend`) and screenshot every screen in live mode against the real API. Vitest on fixtures is not enough.
4. **Records:** new `C-` entries copied verbatim into SYSTEMS.md.
5. **Findings:** changes Codex must make go back as a prompt and are listed in the RES.

Codex still never merges into `main`, and never edits Kiro's files (`SYSTEMS.md`, `ROADMAP.md`, `WHAT_AM_I_DOING_NOW.md`, this file, `contracts/`, generated clients). Pushing still needs the user.

## Update 2026-11-28 (DEC-057): one whole bonus feature per agent after v1; stricter review

Decided by the user.

- **Until v1 is complete** the split above holds.
- **After v1:** Kiro, Codex and Claude Code each take one whole P2 feature and do every part of it (backend, contract, migration, UI, tests, docs) in their own worktree and branch. When it is merged, the agent takes the next feature.
- **Shared files:** each feature reserves one migration number before work starts. Contract changes merge one at a time; the later branch rebases and regenerates the clients (never hand-merges generated code). Tracking files (ROADMAP, SYSTEMS, WHAT_AM_I_DOING_NOW, this file) stay Kiro's; other agents report in their own status files.
- **Kiro reviews and merges every feature** with the DEC-053 steps, plus this checklist (user, 2026-11-28):
  1. **Edge cases:** empty, missing, null, duplicate, oversized and concurrent inputs; every failure path has a test, not only the happy path.
  2. **Input bounds:** every numeric input is checked at the trust boundary for its real range. Zero, negative, non-integer, overflow (above 2^53 and int64) and wrong-type values are refused where only positive values make sense; the contract states `minimum`/`exclusiveMinimum` and the handler enforces it. A test covers each boundary (0, 1, -1, max, max+1).
  3. **Tests that could break it:** the full backend suite with both databases, the golden suite, agents `check.sh`, frontend typecheck, lint and vitest, mcp and sdk tests, the deploy checks, and the 3× demo run. A feature that breaks any of them is not merged.
  4. **Fail closed:** no new path turns MISSING or ERROR into success; provenance stays labelled; holdouts stay sealed.

## Update 2026-12-01 (DEC-066): finishing v1 with three agents

Claude Code returns in its own worktree `../time-machine-claude` on `feat/claude-v1`. It owns `README.md`, `docs/EVALUATION.md`, `docs/SUBMISSION.md`, `scripts/eval/`, `tests/eval/` and `docs/CLAUDE_STATUS.md`; its tasks are in `docs/CLAUDE_TASKS.md`. Codex's paths are unchanged. Kiro keeps `main`, `contracts/`, `backend/`, `tests/deploy/`, the tracking files and `docs/KIRO_LOG.md`, and reviews and merges both branches (DEC-053). Bonus work starts only when the user agrees v1 is complete.

## Update 2026-12-01 (DEC-067): bonus work

Kiro (on `main`): P2-01, P2-08, P2-28, P2-09. Claude Code (`feat/claude-bonus`): P2-03, P2-07, P2-05 (`docs/CLAUDE_TASKS.md` CB1 to CB3). Codex: close P2-02 and P2-17 only (C38). Each feature owns new files plus its own contract additions; migrations 0006 (P2-01), 0007 (P2-03), 0008 (P2-08), 0009 (P2-05), 0010 (P2-28) are reserved. Kiro merges only if `g3_demo.sh 3` still passes.

## Update 2026-12-01 (DEC-068): bonus by whole feature areas

Kiro: access control (P2-21, migration 0006), then per-tenant fairness (P2-23, 0008), then branching timelines (P2-01, 0010). Claude Code: the GitHub integration (P2-15 + P2-04, 0007), then bisect (P2-03, 0009), then the jury (P2-05, 0011). Codex: C38 only. Kiro publishes `auth.Can` first so Claude Code builds its permission checks against it. This replaces the DEC-067 list; its merge rules stay.
