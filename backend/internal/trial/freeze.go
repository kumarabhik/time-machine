package trial

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/judge"
	"timemachine/backend/internal/storage"
)

// Row is one stored case of prosecutor_tests.
type Row struct {
	CaseID       string
	Status       string // "accepted" or "rejected"
	RejectReason string
	ContractRule string
	Case         json.RawMessage
}

// Frozen is the case set of one investigation, written once.
type Frozen struct {
	Rows []Row  // sorted by case id
	Hash string // hashes.test_set_hash of every verdict
}

// SetHash is the hash of a case set: the canonical JSON of all rows sorted by case id. The case
// JSON is decoded first, so key order and spacing cannot change the hash.
func SetHash(rows []Row) (string, error) {
	sorted := slices.Clone(rows)
	slices.SortFunc(sorted, func(a, b Row) int { return strings.Compare(a.CaseID, b.CaseID) })
	doc := make([]map[string]any, 0, len(sorted))
	for _, r := range sorted {
		dec := json.NewDecoder(bytes.NewReader(r.Case))
		dec.UseNumber()
		var c any
		if err := dec.Decode(&c); err != nil {
			return "", fmt.Errorf("trial: case %s is not JSON: %w", r.CaseID, err)
		}
		doc = append(doc, map[string]any{
			"case_id": r.CaseID, "status": r.Status, "reject_reason": r.RejectReason, "contract_rule": r.ContractRule, "case": c,
		})
	}
	return storage.CanonicalDigest(doc)
}

func frozenOf(rows []Row) (Frozen, error) {
	slices.SortFunc(rows, func(a, b Row) int { return strings.Compare(a.CaseID, b.CaseID) })
	h, err := SetHash(rows)
	if err != nil {
		return Frozen{}, err
	}
	return Frozen{Rows: rows, Hash: h}, nil
}

type queryer interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func loadRows(ctx context.Context, q queryer, investigationID string) ([]Row, error) {
	rows, err := q.Query(ctx, `SELECT case_id, status, COALESCE(reject_reason, ''), COALESCE(contract_rule, ''), case_json
		FROM prosecutor_tests WHERE investigation_id = $1 ORDER BY case_id`, investigationID)
	if err != nil {
		return nil, fmt.Errorf("trial: load cases: %w", err)
	}
	defer rows.Close()
	var out []Row
	for rows.Next() {
		var r Row
		if err := rows.Scan(&r.CaseID, &r.Status, &r.RejectReason, &r.ContractRule, &r.Case); err != nil {
			return nil, fmt.Errorf("trial: load cases: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Freeze writes the batch of cases, accepted and rejected, in one transaction or not at all. The
// first freeze of an investigation wins: a later call changes nothing and returns the stored set.
// The hash is computed from the stored rows, so every caller sees the same one.
func Freeze(ctx context.Context, db *pgxpool.Pool, investigationID string, v Validated) (Frozen, error) {
	var f Frozen
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		var err error
		f, err = FreezeTx(ctx, tx, investigationID, v)
		return err
	})
	if err != nil {
		return Frozen{}, err
	}
	return f, nil
}

// FreezeTx is Freeze inside the caller's transaction, for a stage that must write everything in
// the worker's completion transaction: if that transaction is rolled back, nothing stays.
func FreezeTx(ctx context.Context, tx pgx.Tx, investigationID string, v Validated) (Frozen, error) {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, "prosecutor_tests:"+investigationID); err != nil {
		return Frozen{}, fmt.Errorf("trial: freeze cases: lock: %w", err)
	}
	stored, err := loadRows(ctx, tx, investigationID)
	if err != nil {
		return Frozen{}, err
	}
	if len(stored) == 0 {
		for _, c := range v.Cases {
			status, reason := "accepted", any(nil)
			if !c.Accepted {
				status, reason = "rejected", c.RejectReason
			}
			caseJSON := []byte(c.Stored)
			if !json.Valid(caseJSON) { // an input that was not JSON is kept as a JSON string
				if caseJSON, err = json.Marshal(string(c.Stored)); err != nil {
					return Frozen{}, fmt.Errorf("trial: freeze cases: case %s: %w", c.CaseID, err)
				}
			}
			var rule any
			if c.ContractRule != "" {
				rule = c.ContractRule
			}
			if _, err := tx.Exec(ctx, `INSERT INTO prosecutor_tests (id, investigation_id, case_id, case_json, visibility, status, reject_reason, contract_rule)
				VALUES ($1, $2, $3, $4, 'visible', $5, $6, $7)`,
				storage.StableID("pt", investigationID, c.CaseID), investigationID, c.CaseID, caseJSON, status, reason, rule); err != nil {
				return Frozen{}, fmt.Errorf("trial: freeze cases: insert case %s: %w", c.CaseID, err)
			}
		}
		if stored, err = loadRows(ctx, tx, investigationID); err != nil {
			return Frozen{}, err
		}
	}
	return frozenOf(stored)
}

// LoadFrozen returns the stored set, or false when nothing was frozen yet.
func LoadFrozen(ctx context.Context, db *pgxpool.Pool, investigationID string) (Frozen, bool, error) {
	rows, err := loadRows(ctx, db, investigationID)
	if err != nil || len(rows) == 0 {
		return Frozen{}, false, err
	}
	f, err := frozenOf(rows)
	return f, err == nil, err
}

// Validated rebuilds the validation result of a stored set, with its adequacy counts, from the
// stored rows and the contract. A stored accepted case whose rule the contract does not have is
// an error: the contract is pinned by hash, so this means the wrong contract was passed.
func (f Frozen) Validated(c *judge.Contract) (Validated, error) {
	var out Validated
	for _, r := range f.Rows {
		cv := CaseVerdict{CaseID: r.CaseID, ContractRule: r.ContractRule, Stored: r.Case}
		if r.Status != "accepted" {
			cv.RejectReason = r.RejectReason
			out.Cases = append(out.Cases, cv)
			out.Adequacy.Rejected++
			continue
		}
		var rule *judge.Rule
		for i := range c.Rules {
			if c.Rules[i].ID == r.ContractRule {
				rule = &c.Rules[i]
			}
		}
		if rule == nil {
			return Validated{}, fmt.Errorf("trial: stored case %s names rule %q, which the contract does not have", r.CaseID, r.ContractRule)
		}
		var jc judge.Case
		var flag struct {
			Varies bool `json:"varies_from_capture"`
		}
		if err := json.Unmarshal(r.Case, &jc); err != nil {
			return Validated{}, fmt.Errorf("trial: stored case %s: %w", r.CaseID, err)
		}
		if err := json.Unmarshal(r.Case, &flag); err != nil {
			return Validated{}, fmt.Errorf("trial: stored case %s varies_from_capture: %w", r.CaseID, err)
		}
		jc.Suite = judge.SuiteAdversarial
		cv.Accepted, cv.Case, cv.Valid, cv.Varied = true, jc, isValidBranch(rule.Expect.AllowedStatus), flag.Varies
		out.Cases = append(out.Cases, cv)
		out.Adequacy.Accepted++
		if cv.Valid {
			out.Adequacy.Valid++
		} else {
			out.Adequacy.Invalid++
		}
		if cv.Varied {
			out.Adequacy.Varied++
		}
	}
	return out, nil
}
