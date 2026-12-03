# Hash-linked evidence ledger (P2-28, design §33.17)

The evidence ledger (`evidence_ledger`) was append-only from the start: a database trigger refuses `UPDATE` and `DELETE`. Migration 0013 adds a hash chain on top, so a change made by someone who can bypass that trigger (a database administrator, a restored backup, a bug) is detected.

## How the chain works

- Every entry stores `prev_hash` (the hash of the entry before it) and `entry_hash`.
- `entry_hash` is the SHA-256 of a fixed JSON document: the investigation ID, `prev_hash`, the entry key (E001, E002, ...), source, expected, observed, run ID, digest, result and the creation time. Changing any of these, or the order, changes every hash after it.
- The first entry's `prev_hash` is a value derived from the investigation ID (`Genesis`).
- Entries are written in one place, `ledger.Append`, inside the caller's transaction and under the investigation's row lock. The jury, bisect, pull-request, branch, Judge and every other writer use it, so all of them chain.
- A unique index on `(investigation_id, prev_hash)` stops two entries from sharing a parent (a fork).

## Entries written before the chain existed

Rows that were in the table before migration 0013 have no hashes and are **never rewritten**. The verifier reports them as `legacy`. The first hashed entry of such an investigation takes, as its `prev_hash`, a digest of those legacy rows, so editing a legacy row later breaks the chain at that entry. A ledger that is only legacy is reported as `LEGACY_UNCHAINED`: nothing about its content is proven.

## Verification

`GET /investigations/{id}/ledger/verification` recomputes the chain on every call (permission: `view`).

| Status | Meaning |
|---|---|
| `VALID` | every entry is hash-linked and recomputes |
| `VALID_WITH_LEGACY_PREFIX` | the chain recomputes; the first entries predate it |
| `LEGACY_UNCHAINED` | all entries predate the chain; nothing is proven |
| `EMPTY` | no entries |
| `BROKEN` | a gap, a reorder, an edited row, an unhashed row after the chain started, a wrong parent pointer, or an anchor that does not match. `failure` names the first bad entry |

It fails closed: a database error is an error, never `VALID`.

## The external anchor

A chain alone cannot detect a removed tail, or an attacker who rewrites every row and recomputes every hash. `POST /investigations/{id}/ledger/anchor` (permission: `configure`, admin) verifies the chain and appends one JSON line (head key, head hash, entry count, time) to `<anchor dir>/<investigation id>.jsonl`, outside the database. The anchor directory is `TM_LEDGER_ANCHOR_DIR` (a separate Docker volume `ledger-anchors` in the compose file). Later verifications compare every anchor with the chain: the anchored entry must exist with the same hash. Entries added after the anchor are fine.

Anchoring is refused (409) when the chain is broken or has no hashed entry. An anchor file that cannot be read or parsed makes the result `BROKEN`, not "unanchored".

## Limits (read these)

- The anchor file is on the same host as the API. Someone with access to both the database and that volume can rewrite both. For a stronger anchor, copy the `head_hash` from the anchor response somewhere you control (a commit message, a ticket). The system does not publish it to a third party.
- Without an anchor, a full recomputed rewrite and a removed tail are not detected. The verification response says so in `assumptions`.
- The chain proves that entries were not changed after they were written. It does not prove that what was written was true; that is the job of the trusted observers and the Judge.
- Verdicts and certificates are not changed by this feature, and they do not contain the ledger head.
