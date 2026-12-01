# Time Machine — Patch Court

**Rewind. Reproduce. Repair. Prove it.**

**AI coding agents now write fixes that pass the tests and are still wrong.** Time Machine puts every fix on trial:

1. It **rewinds** to the commit that failed in production.
2. It **reproduces** the real incident in a sandbox, with that commit's code, a snapshot of the data and strict mocks of every outside service.
3. An AI **Defense** writes a fix, and an AI **Prosecutor** writes test cases meant to break it.
4. A **deterministic Go Judge, not an AI,** rules **PROVEN** or **GUILTY** from trusted observations (HTTP responses, database row changes, outbound calls) against a human-written business contract the AI cannot edit, plus sealed holdout cases the Defense never sees.

Think of it as CI for incident fixes: prove a fix against the real failure before it merges. It is built for the engineer who has to approve a fix (often AI-written) on a stateful, money-moving service.

**The demo story** (synthetic payment service): a refund endpoint crashes with a divide-by-zero on a duplicate refund. The Defense's first fix stops the crash but answers `422 REFUND_EXCEEDS_PAYMENT` where the contract requires `409 ALREADY_REFUNDED`. The service's protected tests still pass. The Judge rules it **GUILTY** from the contract and the holdouts. Given that feedback, the second fix is **PROVEN**. This happened on a real model: in live run RES-095 the Defense and the Prosecutor were live and the Detective was replayed from live run RES-085. The keyless demo replays those two runs' recordings: the Detective's from RES-085, the Defense's and the Prosecutor's from RES-095.

![Verdict screen from a live run: the fake fix judged GUILTY](docs/screenshots/g3/investigations__inv_6a50669c6a20d219__verdict.png)
<sub>Verdict screen of live run RES-089: the model's fake fix, GUILTY because the contract requires 409 for an already refunded payment.</sub>

---

## Run the demo (no API key)

The demo runs in **REPLAY mode**: the AI agents' answers are served from recordings of real live model calls, labelled `live-recorded`. A recording miss fails closed (`RECORDED_RESPONSE_UNAVAILABLE`); nothing falls back to a near match or a hardcoded answer. Everything else (the build, the sandbox, the database, the Judge) runs for real.

**Prerequisites:** Docker with Compose v2 (Docker Desktop on Windows or macOS, or Docker Engine on Linux), `git`, `bash` (Git Bash on Windows), Go 1.26+, Python 3.11+ with [`uv`](https://docs.astral.sh/uv/), `curl`. Ports 18080, 15173, 18090, 55432 and 55433 must be free on 127.0.0.1.

```bash
git clone https://github.com/kumarabhik/time-machine && cd time-machine

# One-time setup: the demo service's faulty Git history, the trusted sandbox images,
# and the fixture database template.
uv run --no-project python -I scripts/build_demo_history.py --verify
bash scripts/build_images.sh
docker compose up -d --build --wait tm-db sandbox-db
bash scripts/build_fixture_template.sh

# Start everything (API, worker, Docker proxy, agents, courtroom UI). No .env is needed.
docker compose up -d --build --wait

# Run the full demo once: 4 incidents through reproduction, then the refund trial.
bash tests/deploy/g3_demo.sh 1
```

A passing run took about 5.5 minutes on the laptop in [docs/EVALUATION.md](docs/EVALUATION.md) and ends with:

```text
       verdicts ['GUILTY', 'PROVEN'] | agent messages 4 | not REPLAY []
PASS  run 1
----- G3: 1 of 1 runs passed
```

Then open the courtroom at **<http://127.0.0.1:15173>**: the docket lists the incidents; each investigation has the live trial, the verdict and certificate, the split timeline and the previous-commit counterfactual.

**Verified on 2026-12-01** on x86-64 (Windows 11, Docker Desktop 29.2.1): a clean checkout with no `var/` and no `.env`, the setup steps above, then `bash tests/deploy/fresh_install.sh`, which runs the same compose stack on brand-new volumes. The demo passed 1 of 1 with 4 agent calls and 0 recording misses, in 8 min 0 s including the image builds. That run does not start the UI container ([docs/CLAUDE_STATUS.md](docs/CLAUDE_STATUS.md) CC-RES-003). **ARM has not been tested.**

**Live mode (optional).** Put `LLM_MODE=live`, `LLM_PROVIDER=groq` and `GROQ_API_KEY=...` in `.env` (copy `.env.example`), then `docker compose up -d`. Every investigation is capped at 12 provider requests, 3 patch attempts and 12 minutes. On Groq's free tier (8,000 tokens per minute) a live trial often waits out rate limits.

---

## Measured results

Full tables, method and limits: [docs/EVALUATION.md](docs/EVALUATION.md). Reproduce every number with `bash scripts/eval/run_eval.sh` (no LLM call). Every rate is k of n with an exact 95% interval; Judge and live results are never pooled.

| What | Result |
|---|---|
| **Judge, 41 hand-written golden cases, no LLM:** catch rate (bad patches judged GUILTY) | **22 of 23** (95% CI 78.1% to 99.9%) |
| Judge: false validation (bad patches judged PROVEN) | **0 of 23** (95% CI 0% to 14.8%) |
| Judge: false conviction (good patches judged GUILTY) | **0 of 4** (95% CI 0% to 60.2%) |
| **System, live, Groq `openai/gpt-oss-120b`:** 7 user-approved runs, 12 patch attempts | Reported case by case, not as a rate (the setup changed between runs). Latest run: fake fix GUILTY, second fix PROVEN, 6 min 20 s |
| **Reproduction, replay mode:** baselines that matched the incident's strict failure signature | 12 of 12 in the counted G3 pass; 81 of 83 across every stored investigation (both misses were the refund case before ERR-047 was fixed) |
| **Timing, replay mode:** one verified trial attempt / one whole trial | median 110.4 s (n = 14) / median 348.8 s (n = 7) |

The one bad golden patch not judged GUILTY was judged UNPROVEN (its evidence was incomplete, so the Judge failed closed); none was accepted.

---

## Honest limits

- **Synthetic data, one service.** One instrumented Go payment service with synthetic customers and three seeded bugs. No production data is used anywhere.
- **Replay vs live.** The keyless demo replays recorded agent answers from real model runs. Seven live runs were made, under changing setups; they are case reports, not a success rate.
- **Fidelity is APPROXIMATE.** Reproduction replays the captured request against a snapshot of the database state and strict mocks; production timing and concurrent traffic are not reproduced. The verdict screen states this on every case.
- **Small samples.** The Judge's golden rates rest on 23 bad and 4 good patches; the intervals above show what that leaves open.
- **3 repeats catch common flakes, not rare ones.** Every case runs 3 times on a fresh database clone with the case order rotated. That detects a failure occurring in at least 63.2% of runs at 95% confidence, assuming independent runs, which scheduler-dependent races are not (design §35.3).
- **Groq free tier.** 8,000 tokens per minute and 200,000 per day, which allows only a few live trials a day.
- **Docker isolation is not a full security boundary.** Sandboxes run with no network, memory/CPU/PID limits, a read-only root filesystem, a non-root user and dropped capabilities, behind a restricted Docker proxy; untrusted multi-tenant use would need microVMs (P3).
- **Tested on x86-64 only** (Windows 11 + Docker Desktop). ARM is untested.

---

## How it works

| Role | What it does | Implementation |
|---|---|---|
| Detective | Ranked hypotheses, each citing evidence IDs; each hypothesis is tested by a causal experiment in the sandbox | Python agent |
| Defense | Minimal search/replace patch inside an allowlist, at most 3 attempts | Python agent |
| Prosecutor | Declarative adversarial HTTP cases, validated against the contract and frozen per investigation | Python agent |
| **Judge** | Runs every check and issues the verdict | **Deterministic Go code. The AI never decides.** |

Verdicts: **PROVEN** · **MITIGATED** (symptom stopped, cause not experimentally confirmed) · **GUILTY** · **UNPROVEN** (evidence missing; the Judge fails closed) · **UNRESOLVED** (attempts or budget ran out)

Each check is PASS, FAIL, MISSING or ERROR, and MISSING or ERROR never counts as success. Nothing the accused app prints or writes counts as evidence: only the trusted HTTP runner, database row inspector, mock recorder and host monitor. Every verdict comes with an evidence ledger and a certificate (JSON and PDF), and a passing fix can be exported as a Go regression test.

| Language | Component |
|---|---|
| Go | Control-plane API, worker, Judge, sandbox orchestration, demo payment service, Go SDK |
| Python | Agent service (Detective, Defense, Prosecutor) |
| TypeScript | Courtroom UI (React), MCP server |
| C++17 | `warden`: sandbox PID 1 supervisor and metering |

All components talk over HTTP+JSON or a CLI contract defined in [`contracts/`](contracts/). Full design: [Time_Machine_Patch_Court_Design_v3.0.md](Time_Machine_Patch_Court_Design_v3.0.md).

```text
contracts/        OpenAPI, JSON schemas, business contracts (single source of truth)
backend/          Go control plane + worker + Judge
agents/           Python agent service and its recordings
frontend/         React courtroom UI
warden/           C++17 sandbox supervisor
sdk/              Go SDK (recover middleware, collector); Python and Node SDKs
mcp/              Time Machine MCP server
demo/             Demo service, fixtures, protected tests, sealed holdouts
tests/            Deploy, chaos, security, classifier and evaluation tests
scripts/          Builds, contracts, evaluation harness
.kiro/            Kiro specs, steering, hooks, MCP settings
docs/             Evaluation, submission draft, logs, screenshots
```

## What works, and the evidence

| Component | Evidence |
|---|---|
| The full demo end to end, 3 times in a row, replay mode, no key | `bash tests/deploy/g3_demo.sh 3`: 3 of 3 (SYSTEMS.md RES-096) |
| The headline story on a real model | RES-095 (Defense and Prosecutor live, Detective replayed from RES-085): fake fix GUILTY, second fix PROVEN, 6 min 20 s, 8 of 12 provider requests |
| Fresh install on new volumes, whole demo, 0 recording misses | `bash tests/deploy/fresh_install.sh` (RES-097, CC-RES-003) |
| Deterministic Judge: golden G1 to G10 and the [v1] J-tests | `cd backend && go test ./internal/judge/`; [docs/EVALUATION.md](docs/EVALUATION.md) |
| Sandbox isolation | `bash tests/deploy/check_isolation.sh`: 15 passed, 0 failed |
| C++ warden: timeout, signal forwarding, orphan reaping, OOM, fork bomb, no network | `bash tests/chaos/run_chaos.sh`: C1 to C6 |
| Prompt-injection text in the code under trial changes no verdict | `TestD08_AnInjectionInTheCodeChangesNoVerdict` (RES-097) |
| Contracts with generated Go, TypeScript and Python clients | `bash scripts/gen-contracts.sh` |
| Backend, agents, UI, MCP and SDK suites | `cd backend && go test ./...` (needs `tm-db` and `sandbox-db`), `bash agents/scripts/check.sh`, `cd frontend && npx vitest run` |

## Built with Kiro

How Kiro was used (specs, hooks, steering, agent sessions), taken only from the dated entries in [docs/KIRO_LOG.md](docs/KIRO_LOG.md): see [docs/SUBMISSION.md](docs/SUBMISSION.md#how-kiro-was-used).

## Project tracking

[ROADMAP.md](ROADMAP.md) · [PLAN_10_DAYS.md](PLAN_10_DAYS.md) · [SYSTEMS.md](SYSTEMS.md) · [WHAT_AM_I_DOING_NOW.md](WHAT_AM_I_DOING_NOW.md) · [AGENTS.md](AGENTS.md)

## License

[MIT](LICENSE)
