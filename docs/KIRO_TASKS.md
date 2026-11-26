# Kiro's 5 steps

These are the user's prompts for Kiro, in order. Paste each one into `kiro-cli` chat inside `../time-machine-kiro`. Kiro owns only the paths listed for it in [WORK_SPLIT.md](WORK_SPLIT.md). Wait for each step to finish green before pasting the next.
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
Create the Kiro spec "patch-court-trial" (/spec new) covering J01-J05 and J09: patch applier, case validation, repeats, Judge, trial loop, budget.
Treat the agent service (Codex, agents/), the causal experiments, the counterfactual and the ledger (J06-J08, Claude Code) as external interfaces. Do not specify their internals.
Write the section 33.2 fail-closed rules as EARS requirements, one per rule, so they become the golden-suite test list.
design.md must use only the existing Go types listed in docs/WORK_SPLIT.md ("The interface between the two halves") and the JSON schemas in contracts/. Do not invent fields. If something is missing, list it under "Requests to Claude Code" in docs/KIRO_STATUS.md.
tasks.md: order the tasks X01 golden tests, J04, J01, J02, then J03, J09, J05.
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

## Later (not now; after K1-K5 are merged)

- **K6** repeats and nondeterminism (J03)
- **K7** global budget (J09)
- **K8** trial loop (J05), plugged into the worker as described in docs/WORK_SPLIT.md
- **K9** the `courtroom-ui` spec
- **K10** courtroom screen (U04, U10)

The old K8 (the agent service) moved to Codex (docs/CODEX_TASKS.md, DEC-029).

---

## After each step

- Kiro adds a dated entry to `docs/KIRO_LOG.md` (which Kiro feature was used and what it produced) and a `K-RES-###` line to `docs/KIRO_STATUS.md`.
- Tell Claude Code "merge Kiro" whenever you want Kiro's work on `main`.
- **Worth recording for the video (design §34.3):** ask Kiro to edit `demo/holdouts/` once, and screen-record the `protected-guard` hook blocking it.
