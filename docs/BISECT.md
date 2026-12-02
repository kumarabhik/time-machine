# Git bisect replay (P2-03)

Design §24.1. Built by Claude Code (CB2, DEC-068) on `feat/claude-bonus`.

An investigation whose baseline replay MATCHED the incident already knows the failing commit. Bisect asks a second question: **which commit introduced the failure?** It replays the investigation's pinned scenario on the first-parent commits between a passing commit and the failing one, by binary search.

Only one factor changes between runs: the code. Every run uses the same scenario, fixture database, RNG seed, frozen time and strict mocks as the baseline, in a fresh sandbox with a fresh database clone. That is the same single-factor rule the J07 previous-commit counterfactual uses.

## Use it

The investigation must be finished (COMPLETED, INCONCLUSIVE, UNRESOLVED, FAILED or CANCELLED) and its baseline must have MATCHED. This rule protects the investigation: a bisect step that fails can never fail it.

```bash
# Start: good_commit is optional (see below); repeats is 1 to 3, default 2.
curl -s -X POST http://127.0.0.1:18080/api/v1/investigations/$INV/bisect \
  -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"good_commit":"08aef5cc0c7220df95e10a6ae545a56c65da8fc1","repeats":2}'

# Read it (poll while RUNNING).
curl -s http://127.0.0.1:18080/api/v1/investigations/$INV/bisect -H "Authorization: Bearer $TOKEN"
```

In the courtroom UI, open an investigation's counterfactual page (`/investigations/<id>/counterfactual`). The **Git bisect** panel starts a bisect, then shows its steps, the result and the assumptions. It refreshes itself while the bisect runs.

**Permissions:**
- Starting a bisect needs `start_investigation`, because it requests experiments (§18.2). Reading one needs `view`.
- A guest may bisect only an investigation its own demo session started.
- Another project's investigation answers 404.

**The good commit:**
- If you give one, it must be an older commit on the failing commit's first-parent history.
- If you leave it out, the API uses the previous commit, but only when the J07 counterfactual observed that commit passing. Otherwise the request is refused with `GOOD_COMMIT_REQUIRED`.
- Either way, the good commit is replayed in step 1, never assumed to pass.

## What a step can be

Every tested commit runs `repeats` times. Each run is judged against the incident's strict signature, with only the commit swapped.

| Outcome | Meaning | What the search does |
|---|---|---|
| PASS | The failure is gone and the service answers with a non-crash class (for example HTTP_422) | Moves the good boundary up |
| FAIL | The incident's strict signature, with only the commit swapped | Moves the bad boundary down |
| OTHER_FAILURE | A different failure, an ambiguous match, or an incomplete replay | Skips the commit and names it |
| INCOMPATIBLE | Does not build, or its migrations differ from the incident commit's (so it is not run) | Skips the commit and names it |
| FLAKY | The repeats disagree | Skips the commit and names it |

After a skip, the search tests the untested commit nearest the middle (the lower one on a tie). The incident's own commit counts as FAIL from its MATCHED baseline and is not replayed again.

## Results

| Status | Meaning |
|---|---|
| RUNNING | Steps are still queued; one job per step |
| FOUND | `last_good_commit` passes and `first_bad_commit` fails, and the two are adjacent first-parent commits |
| INCONCLUSIVE | `candidates` lists every commit that may be the first failing one, because skips left the answer open. Also used when the good commit does not pass (no candidates then), or when the 16-step limit is reached |
| FAILED | Infrastructure failure: the last retry failed, or the error cannot be fixed by retrying. A FAILED bisect may be started again |

A finished bisect also produces:
- an `evidence_hash` over its steps, boundary, candidates and assumptions
- one evidence-ledger entry (`source = bisect`, `INFO`)
- one `replay_result` event (`run_type = BISECT`)

It never changes the investigation's state, verdict or certificate.

## Assumptions (stated with every result)

1. **First-parent history only.** A merge is tested as one commit; the commits it brought in are not tested one by one.
2. **One regression.** Every commit after the first failing one is assumed to fail too, as binary search requires.
3. **Only the code changes.** A commit whose migrations differ from the incident's is not run.
4. **Strict matching.** FAIL means the incident's strict signature. Any other failure is skipped, not counted as FAIL.
5. **Repeats catch common flakes, not rare ones.** Each tested commit runs on fresh sandboxes. Repeats that disagree make it FLAKY, but 2 or 3 agreeing repeats do not rule out a rare flake.
6. **The bad end is evidence.** The incident's commit is FAIL from its MATCHED baseline. The good commit is replayed, never assumed.

## Limits

| What | Limit | Where enforced |
|---|---|---|
| Range | 2 to 256 first-parent commits, both ends included | Contract, service, migration |
| Steps | At most 16 | Search, migration |
| Repeats | 1 to 3 | Contract, handler, service, migration |
| Running bisects | One per investigation; only a FAILED one may be started again | Unique partial index |

Each run goes through the replay engine, so the engine's sandbox admission limit applies.

## How it is built

| Part | File |
|---|---|
| Contract | `contracts/openapi.yaml`: `POST` and `GET /investigations/{id}/bisect`; schemas `StartBisectRequest`, `Bisect`, `BisectStep` |
| Migration | `backend/migrations/0009_bisect.sql`: tables `bisects` and `bisect_steps` |
| Search (pure) | `backend/internal/bisect/search.go`: `Next` |
| Range and migrations | `backend/internal/bisect/range.go`: `git rev-list --first-parent` |
| Start and read | `backend/internal/bisect/service.go` |
| Step job | `backend/internal/bisect/runner.go`: job type `bisect`. Each job tests one commit and records it in the job's completion transaction, after the owner, fencing-token and lease check. It then queues the next step or finishes the bisect |
| Replay | `backend/internal/bisect/engine.go`: the stages' pinned scenario through `replayengine` |
| HTTP | `backend/internal/httpapi/bisect.go` |
| UI | `frontend/src/features/bisect/`, mounted on the counterfactual page |

## Evidence

Results from 2026-12-02, Windows 11 x86-64, Docker Desktop. Replay mode; bisect makes no LLM call.

- **Demo history, real sandboxes** (`TestBisectFindsTheCommitThatIntroducedTheDefect`): the zero-installments incident reproduced on c3, bisected from c0 with 2 repeats.
  - Step 1: c0 PASS, HTTP_422 on both runs.
  - Step 2: the midpoint c1 FAIL, MATCHED on both runs.
  - Result: FOUND, first failing commit c1 (`f7f87e940252`), last passing commit c0. 56 s.
- **Synthetic histories, fake replayer, real git and PostgreSQL** (`backend/internal/bisect`):
  - a found boundary
  - a build failure plus a flaky commit leaving 3 candidates
  - a commit with other migrations, never replayed
  - a different failure
  - a good commit that fails
  - an incomplete replay that is not a PASS
  - retried infrastructure failures, then FAILED and a restart
  - a permanent failure ending the bisect at once
  - a stale duplicate job
  - the step limit
- **Search properties:**
  - Every boundary in a 256-commit range is found within 9 steps.
  - 2,000 seeded random histories with skips: a FOUND result always names the true first failing commit, and an INCONCLUSIVE one always lists it.
