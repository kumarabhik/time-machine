# Work split: Kiro and Claude Code

Decided by the user on 2026-11-26 (DEC-024; answers OD-06). Two AI agents build the rest of v1 at the same time. This file says who owns what, so they never edit the same file.

## The rule

**Every path has exactly one owner. An agent only creates, edits or deletes files it owns.** If it needs a change in a file it doesn't own, it writes a request in its own status file and the owner makes the change.

## Where each agent works

| | Kiro | Claude Code |
|---|---|---|
| Folder | `../time-machine-kiro` (a git worktree) | `time-machine/` (the main checkout) |
| Branch | `feat/kiro-patch-court-trial` | `main` |
| Merges | Claude Code merges Kiro's branch into `main` when the user asks; Kiro never merges or rebases | — |

Separate worktrees mean neither agent's `git add` can pick up the other's half-finished files.

## Who owns which paths

### Kiro owns (design §34.3: specs `patch-court-trial` and `courtroom-ui`)

| Path | Roadmap items |
|---|---|
| `.kiro/specs/patch-court-trial/`, `.kiro/specs/courtroom-ui/` | F03 |
| `backend/internal/judge/` (new), including the golden table tests transcribed from design §32.10 and §33.19 | J04, X01 |
| `backend/internal/patch/` (new) | J01 |
| `backend/internal/trial/` (new) | J02, J03, J09, then J05 |
| `agents/` (the Python agent service) | A01, A02, A08, then A03–A07 |
| `frontend/src/features/courtroom/`, `frontend/src/features/verdict/` (new) | U04, U06, U10 |
| `docs/KIRO_LOG.md`, `docs/KIRO_STATUS.md` | F05 |

### Claude Code owns everything else, in particular

| Path | Roadmap items |
|---|---|
| `backend/internal/sandbox/`, `replayengine/`, `runnerapi/`, `backend/cmd/runner/` | S04, S07, S08, R03 |
| `backend/internal/inspector/` (new), `backend/internal/mockrec/` (new) | R02, S04 |
| `backend/internal/collector/`, `manifest/`, `investigation/`, `queue/`, `httpapi/`, `api/`, `timeline/`, `incident/` | M04, M05, M06, T04, Q03–Q05 |
| `contracts/` (shared interface; see below) | — |
| `infrastructure/`, `docker-compose.yml`, `scripts/`, `demo/` | F08, L08, D08, D09 |
| `frontend/` outside the two Kiro folders above (layout, API client, docket, timeline) | — |
| `ROADMAP.md`, `SYSTEMS.md`, `WHAT_AM_I_DOING_NOW.md`, `README.md`, the design doc | tracking |

`go.mod`, `go.sum` and `frontend/package.json` belong to Claude Code. Kiro asks for a new dependency through its status file. Neither agent may edit protected files (AGENTS.md Rule 5.4, Rule 7.2). `tests/golden/` stays human-owned: Kiro's `protected-guard` hook blocks it.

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

- Kiro does **not** edit `ROADMAP.md`, `SYSTEMS.md` or `WHAT_AM_I_DOING_NOW.md`. On its own branch, two edits to the same append-only sections would conflict on every merge.
- Kiro records its progress, errors and decisions in `docs/KIRO_STATUS.md` with IDs `K-ERR-###`, `K-RES-###` and `K-DEC-###`, and its Kiro feature use in `docs/KIRO_LOG.md`.
- When Claude Code merges Kiro's branch, it copies those entries into `SYSTEMS.md`, keeps the `K-` IDs, and ticks the ROADMAP boxes.
- Commits for Kiro's spec work carry the trailer `Kiro-Spec: <spec>/<task-n>`. Spec files are committed **before** the code they drive (design §34.3). Claude Code's commits never carry that trailer.
