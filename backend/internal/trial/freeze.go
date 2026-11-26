package trial

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/judge"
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

// SetHash is the hash of a case set: the canonical JSON of all rows sorted by case id.
func SetHash(rows []Row) (string, error) { return "", errors.New("trial: SetHash not implemented") }

// Freeze writes the batch of cases, accepted and rejected, in one transaction or not at all. The
// first freeze of an investigation wins: a later call changes nothing and returns the stored set.
func Freeze(ctx context.Context, db *pgxpool.Pool, investigationID string, v Validated) (Frozen, error) {
	return Frozen{}, errors.New("trial: Freeze not implemented")
}

// LoadFrozen returns the stored set, or false when nothing was frozen yet.
func LoadFrozen(ctx context.Context, db *pgxpool.Pool, investigationID string) (Frozen, bool, error) {
	return Frozen{}, false, errors.New("trial: LoadFrozen not implemented")
}

// Validated rebuilds the validation result of a stored set, with its adequacy counts, from the
// stored rows and the contract.
func (f Frozen) Validated(c *judge.Contract) (Validated, error) {
	return Validated{}, errors.New("trial: Validated not implemented")
}
