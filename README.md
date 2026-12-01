# Time Machine — Patch Court

**Rewind. Reproduce. Repair. Prove it.**

**AI coding agents now write fixes that pass the tests and are still wrong.** Time Machine puts every fix on trial:

1. It rewinds to the commit that failed.
2. It reproduces the real incident with that commit's code, data and dependencies.
3. It lets an adversarial AI try to break the fix.
4. A **deterministic judge, not an AI,** rules PROVEN or GUILTY against a business contract the AI cannot edit.

Reproduction is the entry ticket; **a verdict you can trust** is the product. Think of it as CI for incident fixes: prove a fix against the real failure before it merges.

**Built for** the engineer who has to approve a fix (often AI-written) on a stateful, money-moving service.

Every candidate repair goes through the **Patch Court**:

| Role | What it does | Implementation |
|---|---|---|
| Detective | Ranked hypotheses, each citing evidence IDs | Python agent |
| Defense | Minimal patch, max 3 attempts | Python agent |
| Prosecutor | Adversarial test cases written to break the patch | Python agent |
| **Judge** | Runs every check and issues the verdict | **Deterministic Go code. The AI never decides.** |

Verdicts: **PROVEN** · **MITIGATED** · **GUILTY** · **UNPROVEN** · **UNRESOLVED**

**What the repeats can and cannot catch.** Every case runs 3 times, each on a fresh database clone, with the case order rotated per repeat. 3 repeats detect a failure that happens in at least 63.2% of runs, at 95% confidence. Rarer flakes can be missed. This assumes independent runs, which scheduler-dependent races are not, so the real power for races is lower (design §35.3). The certificate states the same policy and the seed of the third repeat's order.

> **Status:** in active development for Kiroween 2026 (Frankenstein category). Nothing below is claimed as working until it is listed under "What works" with tests.

## Architecture

| Language | Component |
|---|---|
| Go | Control plane API, worker, Judge, demo payment service, Go SDK |
| Python | Agent service (Detective, Defense, Prosecutor) |
| TypeScript | Courtroom UI (React), MCP server |
| C++17 | `warden`: sandbox PID 1 supervisor and metering |

All components talk over HTTP+JSON or a CLI contract defined in [`contracts/`](contracts/). Full design: [Time_Machine_Patch_Court_Design_v3.0.md](Time_Machine_Patch_Court_Design_v3.0.md).

## Repository layout

```text
contracts/        OpenAPI, JSON schemas, business contracts (single source of truth)
backend/          Go control plane + worker + Judge
agents/           Python agent service
frontend/         React courtroom UI
warden/           C++17 sandbox supervisor
sdk/go/           Go SDK (recover middleware, collector)
demo/             Demo services, fixtures, protected tests, holdouts
tests/            Integration, replay, security, property, golden, chaos, e2e
.kiro/            Kiro specs, steering, hooks, MCP settings
docs/             Architecture, API, threat model, decisions, KIRO_LOG
```

## Quick start

_Coming soon: `docker-compose up` will start every component, with no LLM key needed (replay mode)._

## What works

**Not yet: an end-to-end trial.** The sandbox runner, the AI agents, the Judge and the courtroom screen are still being built (see [ROADMAP.md](ROADMAP.md)).

Built and tested so far:

| Component | Evidence |
|---|---|
| Contracts (OpenAPI + JSON Schemas + business contracts) with generated Go, TypeScript and Python clients | `bash scripts/gen-contracts.sh`: 33 checks, incl. negative cases |
| Go SDK: panic → HTTP 500 + failure event, at-least-once delivery with retries | `cd sdk/go && go test ./...` |
| Demo payment service with a reproducible buggy Git history (zero installments, missing customer, double refund) | `uv run --no-project python -I scripts/build_demo_history.py --verify` |
| Control-plane API: ingest, dedupe, redaction, incident grouping, timeline, deployments, job queue with fencing, investigation state machine | `cd backend && go test ./...` (needs `docker compose up -d tm-db sandbox-db` and `TM_TEST_DATABASE_URL`) |
| Replay rules: strict signature + AMBIGUOUS, response normalization, manifest hashing, fidelity + feasibility | same |
| C++ warden (PID 1 supervisor): timeout, signal forwarding, orphan reaping; chaos C1–C6 under sandbox flags | `docker build -t tm-warden warden/` and `bash tests/chaos/run_chaos.sh` |
| Courtroom UI: docket and timeline scrubber (fixture data, clearly labeled) | `cd frontend && npm test` |

## Measured evaluation

Full tables, method and limits: [docs/EVALUATION.md](docs/EVALUATION.md). Reproduce with `bash scripts/eval/run_eval.sh` (no LLM call).

- **Judge, 41 hand-written golden cases, no LLM:** catch rate 22 of 23 bad patches (95% CI 78.1% to 99.9%); false validation 0 of 23 (95% CI 0% to 14.8%); false conviction 0 of 4 good patches (95% CI 0% to 60.2%).
- **System, live on Groq `openai/gpt-oss-120b`:** seven runs under changing setups, reported one by one, not as a rate. In the latest (RES-095) the model's fake fix was judged GUILTY and its second patch PROVEN.
- **Reproduction, replay mode:** 12 of 12 baselines in the counted G3 pass; 81 of 83 across every stored investigation (95% CI 91.6% to 99.7%), all on the same three demo incidents.

## Project tracking

[ROADMAP.md](ROADMAP.md) · [PLAN_10_DAYS.md](PLAN_10_DAYS.md) · [SYSTEMS.md](SYSTEMS.md) · [WHAT_AM_I_DOING_NOW.md](WHAT_AM_I_DOING_NOW.md) · [AGENTS.md](AGENTS.md)

## License

[MIT](LICENSE)
