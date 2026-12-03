package ledger

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/storage"
)

// Hash chain (design A33.17, roadmap P2-28). Every entry stores the hash of the entry before it
// and its own hash, which covers that previous hash, its key and every field the ledger records.
// Changing, removing or reordering an entry therefore changes every hash after it. Entries written
// before the chain existed have no hashes: they stay as they are (the table is append-only) and
// the first hashed entry is bound to them through a digest of those rows.

// Verification statuses. Only VALID and VALID_WITH_LEGACY_PREFIX mean the chain recomputes.
const (
	StatusValid                 = "VALID"
	StatusValidWithLegacyPrefix = "VALID_WITH_LEGACY_PREFIX"
	StatusLegacyUnchained       = "LEGACY_UNCHAINED"
	StatusEmpty                 = "EMPTY"
	StatusBroken                = "BROKEN"
)

// Anchor statuses. ERROR is never treated as anchored.
const (
	NotAnchored    = "NOT_ANCHORED"
	Anchored       = "ANCHORED"
	AnchorMismatch = "MISMATCH"
	AnchorError    = "ERROR"
)

// Errors AnchorHead returns.
var (
	ErrBroken          = errors.New("ledger: the chain does not verify")
	ErrNothingToAnchor = errors.New("ledger: no hashed entry to anchor")
)

// Failure names the first entry that does not verify.
type Failure struct {
	EntryKey string `json:"entry_key"`
	Reason   string `json:"reason"`
}

// AnchorState is what the external anchor says about the chain.
type AnchorState struct {
	Status     string    `json:"status"`
	HeadKey    string    `json:"head_key,omitempty"`
	HeadHash   string    `json:"head_hash,omitempty"`
	AnchoredAt time.Time `json:"anchored_at,omitempty"`
	Detail     string    `json:"detail,omitempty"`
}

// Verification is the result of recomputing a ledger's chain.
type Verification struct {
	InvestigationID string      `json:"investigation_id"`
	Status          string      `json:"status"`
	Entries         int         `json:"entries"`
	Chained         int         `json:"chained"`
	Legacy          int         `json:"legacy"`
	HeadKey         string      `json:"head_key,omitempty"`
	HeadHash        string      `json:"head_hash,omitempty"`
	Failure         *Failure    `json:"failure,omitempty"`
	Anchor          AnchorState `json:"anchor"`
	Assumptions     []string    `json:"assumptions"`
}

// Genesis is the previous hash of an investigation's first entry.
func Genesis(investigationID string) string {
	return storage.Digest([]byte("tm-ledger-genesis/v1:" + investigationID))
}

type hashed struct {
	Version         int    `json:"v"`
	InvestigationID string `json:"investigation_id"`
	Prev            string `json:"prev"`
	Key             string `json:"key"`
	Source          string `json:"source"`
	Expected        string `json:"expected"`
	Observed        string `json:"observed"`
	RunID           string `json:"run_id"`
	Digest          string `json:"digest"`
	Result          string `json:"result"`
	CreatedAt       string `json:"created_at"`
}

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

// ChainHash is the hash of entry e on top of prev. It covers the investigation, so identical
// entries in two investigations never share a hash.
func ChainHash(investigationID, prev string, e Entry) string {
	b, err := json.Marshal(hashed{Version: 1, InvestigationID: investigationID, Prev: prev, Key: e.Key, Source: e.Source,
		Expected: e.Expected, Observed: e.Observed, RunID: e.RunID, Digest: e.Digest, Result: e.Result, CreatedAt: stamp(e.CreatedAt)})
	if err != nil { // a struct of strings and an int cannot fail to encode
		return ""
	}
	return storage.Digest(b)
}

// legacyDigest binds the rows that predate the chain into its first entry.
func legacyDigest(investigationID string, rows []Entry) string {
	list := make([]hashed, 0, len(rows))
	for _, e := range rows {
		list = append(list, hashed{Version: 0, InvestigationID: investigationID, Key: e.Key, Source: e.Source, Expected: e.Expected,
			Observed: e.Observed, RunID: e.RunID, Digest: e.Digest, Result: e.Result, CreatedAt: stamp(e.CreatedAt)})
	}
	b, err := json.Marshal(list)
	if err != nil {
		return ""
	}
	return storage.Digest(b)
}

type chainRow struct {
	Entry
	prev, hash *string
}

func keyNumber(key string) (int, bool) {
	if len(key) < 2 || key[0] != 'E' {
		return 0, false
	}
	n, err := strconv.Atoi(key[1:])
	return n, err == nil && n > 0
}

// rowsOf reads an investigation's whole ledger in key order.
func rowsOf(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, investigationID string) ([]chainRow, error) {
	rows, err := q.Query(ctx, `SELECT entry_key, source, COALESCE(expected, ''), COALESCE(observed, ''), COALESCE(run_id, ''),
		COALESCE(digest, ''), result, created_at, prev_hash, entry_hash FROM evidence_ledger WHERE investigation_id = $1
		ORDER BY substring(entry_key from 2)::int`, investigationID)
	if err != nil {
		return nil, fmt.Errorf("ledger: read: %w", err)
	}
	defer rows.Close()
	var out []chainRow
	for rows.Next() {
		var r chainRow
		if err := rows.Scan(&r.Key, &r.Source, &r.Expected, &r.Observed, &r.RunID, &r.Digest, &r.Result, &r.CreatedAt, &r.prev, &r.hash); err != nil {
			return nil, fmt.Errorf("ledger: read: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// tail returns the highest key number and the hash the next entry must carry as its parent.
func tail(ctx context.Context, tx pgx.Tx, investigationID string) (int, string, error) {
	rows, err := rowsOf(ctx, tx, investigationID)
	if err != nil {
		return 0, "", err
	}
	if len(rows) == 0 {
		return 0, Genesis(investigationID), nil
	}
	last := rows[len(rows)-1]
	n, ok := keyNumber(last.Key)
	if !ok {
		return 0, "", fmt.Errorf("ledger: unexpected key %q", last.Key)
	}
	if last.hash != nil {
		return n, *last.hash, nil
	}
	legacy := make([]Entry, 0, len(rows))
	for _, r := range rows {
		legacy = append(legacy, r.Entry)
	}
	return n, legacyDigest(investigationID, legacy), nil
}

// Verify recomputes the chain of one investigation of the project and compares it with the
// anchor, if anchors is not nil. It fails closed: a gap, a reorder, an edited or unhashed row
// after the chain started, a fork, or an anchor that does not match is BROKEN.
func Verify(ctx context.Context, pool *pgxpool.Pool, anchors *Anchors, projectID, investigationID string) (Verification, error) {
	var ok bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM investigations i JOIN incidents inc ON inc.id = i.incident_id
		WHERE i.id = $1 AND inc.project_id = $2)`, investigationID, projectID).Scan(&ok); err != nil {
		return Verification{}, fmt.Errorf("ledger: %w", err)
	}
	if !ok {
		return Verification{}, ErrNotFound
	}
	rows, err := rowsOf(ctx, pool, investigationID)
	if err != nil {
		return Verification{}, err
	}
	v := check(investigationID, rows)
	if err := checkAnchor(&v, anchors, rows); err != nil {
		return Verification{}, err
	}
	return v, nil
}

func check(investigationID string, rows []chainRow) Verification {
	v := Verification{InvestigationID: investigationID, Entries: len(rows), Anchor: AnchorState{Status: NotAnchored},
		Assumptions: []string{
			"The hash chain shows that no entry was changed, removed or reordered after it was written, as long as the head hash was recorded somewhere the database cannot rewrite (the anchor).",
			"Without an anchor, an attacker who can rewrite the whole table and recompute every hash is not detected, and neither is a removed tail.",
			"Entries written before the chain existed carry no hashes and are reported as legacy; their content is not proven.",
		}}
	broken := func(key, reason string) Verification {
		v.Status = StatusBroken
		v.Failure = &Failure{EntryKey: key, Reason: reason}
		return v
	}
	var legacy []Entry
	started := false
	expected := ""
	for i, r := range rows {
		want := fmt.Sprintf("E%03d", i+1)
		if n, ok := keyNumber(r.Key); !ok || n != i+1 {
			return broken(want, fmt.Sprintf("gap: expected %s, found %s", want, r.Key))
		}
		v.HeadKey = r.Key
		if r.hash == nil || r.prev == nil {
			if started {
				return broken(r.Key, "unchained entry after the chain started")
			}
			v.Legacy++
			legacy = append(legacy, r.Entry)
			continue
		}
		if !started {
			started = true
			expected = Genesis(investigationID)
			if len(legacy) > 0 {
				expected = legacyDigest(investigationID, legacy)
			}
		}
		if *r.prev != expected {
			if len(legacy) > 0 && v.Chained == 0 {
				return broken(r.Key, "prev_hash does not match the legacy entries before the chain (a legacy entry changed)")
			}
			return broken(r.Key, "prev_hash does not match the previous entry's hash")
		}
		if got := ChainHash(investigationID, *r.prev, r.Entry); got != *r.hash {
			return broken(r.Key, "entry hash does not match its content")
		}
		expected = *r.hash
		v.Chained++
		v.HeadHash = *r.hash
	}
	switch {
	case len(rows) == 0:
		v.Status = StatusEmpty
	case v.Chained == 0:
		v.Status = StatusLegacyUnchained
	case v.Legacy > 0:
		v.Status = StatusValidWithLegacyPrefix
	default:
		v.Status = StatusValid
	}
	return v
}

// checkAnchor compares every anchor written for the investigation with the chain: the entry the
// anchor names must exist and carry the same hash. Entries added after the anchor are fine.
func checkAnchor(v *Verification, anchors *Anchors, rows []chainRow) error {
	if anchors == nil {
		v.Anchor.Detail = "no anchor store is configured"
		return nil
	}
	list, err := anchors.Read(v.InvestigationID)
	if err != nil {
		v.Anchor = AnchorState{Status: AnchorError, Detail: err.Error()}
		failAnchor(v, "anchor", "the anchor could not be read: "+err.Error())
		return nil
	}
	if len(list) == 0 {
		return nil
	}
	hashes := map[string]string{}
	for _, r := range rows {
		if r.hash != nil {
			hashes[r.Key] = *r.hash
		}
	}
	last := list[len(list)-1]
	v.Anchor = AnchorState{Status: Anchored, HeadKey: last.HeadKey, HeadHash: last.HeadHash, AnchoredAt: last.AnchoredAt}
	for _, a := range list {
		if got, found := hashes[a.HeadKey]; !found || got != a.HeadHash {
			v.Anchor = AnchorState{Status: AnchorMismatch, HeadKey: a.HeadKey, HeadHash: a.HeadHash, AnchoredAt: a.AnchoredAt,
				Detail: fmt.Sprintf("the anchor covers %s (%s), the ledger does not contain it", a.HeadKey, a.HeadHash)}
			failAnchor(v, a.HeadKey, "the ledger no longer matches the anchor written at "+stamp(a.AnchoredAt))
			return nil
		}
	}
	return nil
}

// failAnchor turns the result BROKEN unless the chain already failed (the first failure stays).
func failAnchor(v *Verification, key, reason string) {
	if v.Status == StatusBroken {
		return
	}
	v.Status = StatusBroken
	v.Failure = &Failure{EntryKey: key, Reason: reason}
}

// AnchorHead verifies the chain and, if it verifies and has at least one hashed entry, appends
// its head to the investigation's anchor file outside the database.
func AnchorHead(ctx context.Context, pool *pgxpool.Pool, anchors *Anchors, projectID, investigationID string) (Anchor, error) {
	if anchors == nil {
		return Anchor{}, errors.New("ledger: no anchor store is configured")
	}
	v, err := Verify(ctx, pool, anchors, projectID, investigationID)
	if err != nil {
		return Anchor{}, err
	}
	if v.Status == StatusBroken {
		return Anchor{}, fmt.Errorf("%w: %s: %s", ErrBroken, v.Failure.EntryKey, v.Failure.Reason)
	}
	if v.Chained == 0 {
		return Anchor{}, ErrNothingToAnchor
	}
	return anchors.write(Anchor{InvestigationID: investigationID, HeadKey: v.HeadKey, HeadHash: v.HeadHash, Entries: v.Entries})
}
