# Kiro's 10 steps

These are the user's prompts for Kiro, in order. Paste each one into `kiro-cli` chat inside `../time-machine-kiro`. Wait for each step to finish green before pasting the next.
Ownership and rules: [WORK_SPLIT.md](WORK_SPLIT.md). Kiro works only in the paths it owns there.

## Before step 1 (once)

```powershell
kiro-cli login          # opens a browser
kiro-cli whoami         # must show your account
cd C:\Users\kumar\Downloads\XOXO\time-machine-kiro
kiro-cli                # starts chat in the Kiro worktree
```

In chat, run `/hooks` and confirm `protected-guard`, `test-on-write` and `rules-reload` are listed. Add a dated line to `docs/KIRO_LOG.md` saying you did.

Databases must be running (`docker compose up -d --wait tm-db sandbox-db` from either folder).

Each step's work is committed by Kiro on branch `feat/kiro-patch-court-trial`, with the trailer `Kiro-Spec: <spec>/<task-n>`.

---

### Step K1: spec `patch-court-trial` (F03)

```text
Read AGENTS.md, docs/WORK_SPLIT.md and design doc sections 28, 32.5, 32.8, 32.10, 33.2-33.5, 33.15 and 34.3 in Time_Machine_Patch_Court_Design_v3.0.md.
Create the Kiro spec "patch-court-trial" (/spec new) covering J01-J09 and A01-A07.
Write the section 33.2 fail-closed rules as EARS requirements, one per rule, so they become the golden-suite test list.
design.md must use only the existing Go types listed in docs/WORK_SPLIT.md ("The interface between the two halves") and the JSON schemas in contracts/. Do not invent fields. If something is missing, list it under "Requests to Claude Code" in docs/KIRO_STATUS.md.
tasks.md: order the tasks X01 golden tests, J04, J01, J02, J03, J09, A01/A02/A08, then the rest.
Commit only the spec files, before any code.
```

### Step K2: golden suite G1–G10 and the v1 J-tests, all failing first (X01)

```text
From design doc section 32.10 (the G1-G10 rows) and the [v1] J-tests in section 33.19, write Go table tests in backend/internal/judge/golden_test.go.
Copy expected verdicts from the design doc exactly, and cite the row ID in each test name. Do not invent any.
Do not write tests/golden/: it is human-owned, and the protected-guard hook blocks it.
The tests must compile against a stub API and fail. Commit them with the trailer Kiro-Spec: patch-court-trial/<task-n>.
```

### Step K3: fail-closed Judge (J04)

```text
Implement backend/internal/judge so every golden and J-test passes.
Rules: the check states are PASS/FAIL/MISSING/ERROR; MISSING or ERROR is never success; no contract means UNPROVEN; all status dimensions are set; MITIGATED when every check passes but nothing is EXPERIMENTALLY_SUPPORTED (sections 33.2 and 28.3).
Pure Go: no I/O, no clock, no LLM; inputs are plain structs.
Run gofmt, go vet and go test ./internal/judge/ -race from backend/. Do not weaken any test.
```

### Step K4: patch applier (J01)

```text
Implement backend/internal/patch from sections 32.5 and 33.8.
- Defense search/replace edits, each applied only if the search text matches exactly once.
- The editable-path allowlist from the service registration. Refuse protected paths, ".." and absolute paths.
- Atomic: either every edit applies or none does.
- Output: map[path][]byte, which is what sandbox.BuildSpec.Overlay expects, plus a tree hash.
- Replay-literal check with go/ast: a warning, never a verdict.
Test-first, including the failure paths.
```

### Step K5: case validation and adequacy (J02)

```text
Implement backend/internal/trial case validation (sections 32.8, 33.3 and 33.5).
- Validate Prosecutor cases against contracts/case-suite.schema.json and the route's business contract in contracts/business/.
- Freeze the case set per investigation, with a hash.
- Adequacy: at least 3 cases per branch and at least 6 in total, otherwise inadequate, which the Judge treats as MISSING.
- At least 50% of the cases must use varied values.
Test-first.
```

### Step K6: repeats and nondeterminism (J03)

```text
In backend/internal/trial, run each case 3 times, each on a fresh clone. A clone is a new runID or generation passed to the Claude Code replay engine (replayengine.Engine.Replay); never reuse one.
Any disagreement between repeats is NONDETERMINISTIC, which blocks PROVEN. Report it; never drop it (AGENTS.md Rule 5.7).
Unit-test the aggregation logic with a fake runner interface. Leave one Docker integration test behind TM_SANDBOX_DATABASE_URL.
```

### Step K7: global budget (J09)

```text
Implement atomic budget reservations from section 33.15 in backend/internal/trial: 12 agent calls, a 5-minute investigation, 2 sandboxes.
- Reserve before spending. Release on failure. Exhausted means UNRESOLVED or UNPROVEN per section 33.15, never a silent skip.
- Use an injected clock. Include a concurrency test under -race.
```

### Step K8: agent service in replay mode (A01, A02, A08)

```text
In agents/ (Python, uv, FastAPI), build POST /agents/{role} for detective, defense and prosecutor.
- Validate input and output against contracts/agent-io.schema.json (Pydantic models generated from it), with one repair retry.
- LLM_MODE=replay:
  - canonical content-keyed cache;
  - a cache miss returns RECORDED_RESPONSE_UNAVAILABLE, never a near match;
  - every REPLAY response carries recording.origin.
- Honour deadline_ms and idempotency_key: a repeated key returns the stored result.
- No live provider yet; that waits for decision OD-02.
Run ruff check, ruff format --check, mypy --strict src/ and pytest.
```

### Step K9: spec `courtroom-ui` (F03)

```text
Read design doc sections 17, 28.6, 34.7 and 34.8 and frontend/src/lib/verdictCopy.ts.
Create the Kiro spec "courtroom-ui" (/spec new) for U04-U09, using the generated types in frontend/src/api/schema.d.ts only.
Commit the spec before any code.
```

### Step K10: courtroom live trial screen (U04, U10)

```text
Build frontend/src/features/courtroom/ from the courtroom-ui spec.
- Live trial stages (baseline, attempts, Prosecutor cases, verdict) driven by recorded fixtures, using the existing DataSource pattern in frontend/src/api/.
- Every agent message shows its REPLAY/RECORDED/LIVE label and its recording origin.
- Verdict text comes from verdictCopy.ts.
- Only edit files inside frontend/src/features/courtroom/. For a route or nav link in App.tsx or Layout.tsx, write a request in docs/KIRO_STATUS.md.
Run npm run typecheck, npm run lint and npm test.
```

---

## After each step

- Kiro adds a dated entry to `docs/KIRO_LOG.md` (which Kiro feature was used and what it produced) and a `K-RES-###` line to `docs/KIRO_STATUS.md`.
- Tell Claude Code "merge Kiro" whenever you want Kiro's work on `main`.
- **Worth recording for the video (design §34.3):** ask Kiro to edit `demo/holdouts/` once, and screen-record the `protected-guard` hook blocking it.
