# Human jury with logged overrides (P2-05)

Design §28.1 ("Jury: comments on checks; may override with a logged reason") and §33.17 ("A Jury override is recorded beside the checks and never changes them"). Built by Claude Code (CB3, DEC-068) on `feat/claude-bonus`.

**The AI never issues the verdict, and neither does the jury.** Only the deterministic Judge issues a verdict. A human reviewer can do three things, each with a reason:
- comment on the verdict, or on one of its checks
- accept the patch
- reject the patch

A decision that disagrees with the Judge is an **override**: accepting a verdict other than PROVEN, or rejecting a PROVEN one. Every override is logged in the audit events and the evidence ledger, and the Judge's result stays visible and unchanged beside it.

## What changes and what never does

| Stored item | After a jury action |
|---|---|
| `verdicts` rows (verdict, checks, certificate, hashes) | Never changed. The table is immutable by trigger, and a test compares the rows byte for byte |
| `investigations.candidate_verdict`, status, version | Never changed |
| The certificate in the report and the PDF | Never changed. The PDF's ledger section gains the jury line, beside the checks |
| `investigations.human_decision` | ACCEPTED or REJECTED after the latest ACCEPT or REJECT. A comment leaves it as it was |
| `jury_actions` | One new row, append-only (UPDATE and DELETE are refused by trigger) |
| `evidence_ledger` | One `jury` INFO entry. Its line starts with `OVERRIDE:` for an override; its digest covers the full action |
| `audit_events` | One row: `jury.override`, `jury.decision` or `jury.comment` |

All of these are written in one transaction, with the investigation row locked. A refusal writes nothing (fail closed: no action, no change).

## Use it

```bash
# Record (needs review_patch: developer or admin)
curl -s -X POST http://127.0.0.1:18080/api/v1/investigations/$INV/jury \
  -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"action":"REJECT","reason":"a retried refund still double-credits","check":"holdout_suite"}'

# Read (needs view): the Judge's verdict as stored, the human decision, every action oldest first
curl -s http://127.0.0.1:18080/api/v1/investigations/$INV/jury -H "Authorization: Bearer $TOKEN"
```

In the courtroom UI, the **Jury** panel sits on the verdict screen, below the pull-request panel. It shows the Judge's verdict and attempt, the human decision and every action, with an OVERRIDE badge where one applies. Before an override is submitted, the panel says so and states that the verdict and certificate will not change. Nothing is offered on fixture data.

## Rules

| Rule | Value |
|---|---|
| Who may record | `review_patch` (§18.2 "Review candidate patch": developer and admin). Viewers, guests and ingest tokens are refused. The actor must be a named user |
| Who may read | `view` |
| Another organization or project | 404, for reading and writing |
| When | The investigation has finished (COMPLETED, INCONCLUSIVE, UNRESOLVED, FAILED, CANCELLED), and its latest verdict is not NOT_EVALUATED. Otherwise 409 INVESTIGATION_ACTIVE or NO_VERDICT |
| Against what | The latest attempt's verdict; its ID and value are stored with the action |
| Reason | Required, 1 to 2000 characters after trimming, never only whitespace |
| Check | Optional. It must be one of that verdict's checks (422 UNKNOWN_CHECK); format `^[a-z_]{1,64}$` |
| Several decisions | Allowed. Each is logged, and the latest decides `human_decision`. Concurrent decisions are serialized on the investigation row |

## How it is built

| Part | File |
|---|---|
| Contract | `contracts/openapi.yaml`: `POST` and `GET /investigations/{id}/jury`; schemas `JuryActionRequest`, `JuryAction`, `JuryRecord` |
| Migration | `backend/migrations/0011_jury.sql`: `jury_actions`, append-only. A CHECK ties `overrides_judge` to the action and the Judge's verdict |
| Service | `backend/internal/jury/jury.go`: `Record`, `Get` and `OverridesJudge`. No job type |
| HTTP | `backend/internal/httpapi/jury.go`. Permission rows: `RecordJuryAction` needs review_patch, `GetJury` needs view |
| UI | `frontend/src/features/jury/`, mounted on the verdict page |

## Evidence

Results from 2026-12-03, Windows 11 x86-64, PostgreSQL test databases. No LLM call.

- **Service tests** (`backend/internal/jury`, 8 test groups):
  - the override table (10 cases)
  - an override that leaves the verdict rows byte-identical, writes one ledger and one audit row, and keeps `candidate_verdict`, status and version
  - append-only rows
  - agreement and comments that are not overrides
  - a later decision replacing an earlier one
  - 14 refusals that write nothing
  - the 2000-character limit counted in characters
  - 10 concurrent decisions with distinct ledger keys, the last one deciding
  - reads scoped to the project
- **HTTP tests** (`backend/internal/httpapi/jury_test.go`):
  - who may decide: none, ingest, viewer, guest, another organization's admin, developer and admin
  - 13 refusals
  - the report's certificate, scope and `candidate_verdict` unchanged after an override
  - 501 when not wired
- **Mutation check:** 6 of 6 caught:
  - rejecting PROVEN not counted as an override
  - a running investigation accepted
  - an unknown check accepted
  - a NOT_EVALUATED verdict reviewed
  - an override rewriting `candidate_verdict`
  - the permission lowered to `view`
