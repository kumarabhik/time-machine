package collector

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/manifest"
	"timemachine/backend/internal/project"
	"timemachine/backend/internal/storage"
)

// ErrParentMismatch means a new version does not chain onto the latest stored version.
var ErrParentMismatch = errors.New("collector: parent_manifest_hash is not the latest stored version")

// Collect loads evidence, builds and seals the first manifest version for an investigation.
func Collect(ctx context.Context, pool *pgxpool.Pool, investigationID string, reg project.Registration, env Env, v *manifest.Validator) (manifest.Sealed, error) {
	ev, err := LoadEvidence(ctx, pool, investigationID)
	if err != nil {
		return manifest.Sealed{}, err
	}
	m, inputs, err := Build(ctx, ev, reg, env)
	if err != nil {
		return manifest.Sealed{}, err
	}
	return manifest.Seal(m, inputs, v)
}

// Beginner is a pool or a transaction (nested Begin is a savepoint), so a manifest can be stored
// inside a worker's completion transaction.
type Beginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Store writes a sealed manifest. Version 1 must be the first; version n > 1 must name the hash
// of version n-1 as its parent. Stored rows are immutable (trigger replay_manifests_immutable):
// a changed plan is always a new version (§2.1, AGENTS.md Rule 5.6). Storing the identical
// content again is idempotent and returns the existing ID.
func Store(ctx context.Context, pool Beginner, s manifest.Sealed) (string, error) {
	content, err := json.Marshal(s.Manifest)
	if err != nil {
		return "", err
	}
	inputs, err := json.Marshal(s.Manifest.InputStatus)
	if err != nil {
		return "", err
	}
	prov := s.Manifest.Provenance
	if prov == nil {
		prov = map[string]string{}
	}
	provJSON, err := json.Marshal(prov)
	if err != nil {
		return "", err
	}
	m := s.Manifest
	var id string
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		var existingID, existingHash string
		err := tx.QueryRow(ctx, `SELECT id, content_hash FROM replay_manifests
			WHERE investigation_id = $1 AND manifest_version = $2`, m.InvestigationID, m.ManifestVersion).Scan(&existingID, &existingHash)
		switch {
		case err == nil && existingHash == s.ContentHash:
			id = existingID
			return nil
		case err == nil:
			return fmt.Errorf("collector: version %d already stored with different content (manifests are immutable)", m.ManifestVersion)
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}
		if m.ManifestVersion > 1 {
			var parentHash string
			if err := tx.QueryRow(ctx, `SELECT content_hash FROM replay_manifests
				WHERE investigation_id = $1 AND manifest_version = $2`, m.InvestigationID, m.ManifestVersion-1).Scan(&parentHash); err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return fmt.Errorf("%w: version %d is missing", ErrParentMismatch, m.ManifestVersion-1)
				}
				return err
			}
			if parentHash != m.ParentManifestHash {
				return ErrParentMismatch
			}
		}
		id = storage.NewID("man")
		var parent *string
		if m.ParentManifestHash != "" {
			parent = &m.ParentManifestHash
		}
		_, err = tx.Exec(ctx, `INSERT INTO replay_manifests
			(id, investigation_id, manifest_version, content, content_hash, fidelity, input_status_json, provenance_json, parent_manifest_hash)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
			id, m.InvestigationID, m.ManifestVersion, content, s.ContentHash, m.Fidelity, inputs, provJSON, parent)
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return fmt.Errorf("collector: concurrent write of version %d: %w", m.ManifestVersion, err)
		}
		return err
	})
	if err != nil {
		return "", fmt.Errorf("store manifest: %w", err)
	}
	return id, nil
}
