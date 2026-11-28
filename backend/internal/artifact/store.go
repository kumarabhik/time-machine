// Package artifact stores immutable evidence blobs in a local folder addressed by SHA-256
// (v1, design doc §8.5, §32.12, §33.18). Object storage (MinIO/S3) is [P2].
//
// Guarantees:
//   - Blobs are published atomically (temp file, fsync, rename) and only then referenced in the DB.
//   - Every read re-hashes the bytes; a missing or mismatched blob fails closed (ErrDigestMismatch).
//   - Pinned artifacts cannot expire.
package artifact

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/storage"
)

// MaxBlobBytes caps a single artifact (§33.8 archive/size limits).
const MaxBlobBytes = 64 << 20

// Errors.
var (
	ErrNotFound       = errors.New("artifact: not found")
	ErrDigestMismatch = errors.New("artifact: content does not match its digest")
	ErrUnavailable    = errors.New("artifact: no longer available")
	ErrTooLarge       = errors.New("artifact: larger than the limit")
	ErrPinned         = errors.New("artifact: pinned artifacts cannot expire")
)

// Artifact is the metadata row.
type Artifact struct {
	ID           string
	ProjectID    string
	ContentHash  string
	MediaType    string
	SizeBytes    int64
	Availability string
}

// Store is the local content-addressed blob store.
type Store struct {
	Pool *pgxpool.Pool
	Dir  string // root folder, e.g. var/artifacts
}

func (s *Store) blobPath(hash string) (string, error) {
	hexs, ok := strings.CutPrefix(hash, "sha256:")
	if !ok || len(hexs) != 64 {
		return "", fmt.Errorf("artifact: bad digest %q", hash)
	}
	for _, c := range hexs {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return "", fmt.Errorf("artifact: bad digest %q", hash)
		}
	}
	return filepath.Join(s.Dir, "sha256", hexs[:2], hexs[2:]), nil
}

// Put stores data and returns its artifact. Identical content in the same project is stored once.
func (s *Store) Put(ctx context.Context, projectID, mediaType string, data []byte) (Artifact, error) {
	if len(data) > MaxBlobBytes {
		return Artifact{}, ErrTooLarge
	}
	sum := sha256.Sum256(data)
	hash := "sha256:" + hex.EncodeToString(sum[:])
	path, err := s.blobPath(hash)
	if err != nil {
		return Artifact{}, err
	}
	if err := writeAtomic(path, data); err != nil {
		return Artifact{}, err
	}
	a := Artifact{ID: storage.NewID("art"), ProjectID: projectID, ContentHash: hash, MediaType: mediaType,
		SizeBytes: int64(len(data)), Availability: "available"}
	err = s.Pool.QueryRow(ctx, `INSERT INTO artifacts (id, project_id, storage_key, content_hash, media_type, size_bytes)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (project_id, content_hash) DO UPDATE SET availability = 'available'
		RETURNING id`, a.ID, projectID, relKey(hash), hash, mediaType, a.SizeBytes).Scan(&a.ID)
	if err != nil {
		return Artifact{}, fmt.Errorf("artifact row: %w", err)
	}
	return a, nil
}

func relKey(hash string) string {
	hexs := strings.TrimPrefix(hash, "sha256:")
	return "sha256/" + hexs[:2] + "/" + hexs[2:]
}

func writeAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("artifact dir: %w", err)
	}
	if _, err := os.Stat(path); err == nil {
		return nil // content-addressed: same path means same bytes (verified on read)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".staged-*")
	if err != nil {
		return fmt.Errorf("artifact temp: %w", err)
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("artifact write: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("artifact fsync: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("artifact close: %w", err)
	}
	// On Windows the rename fails ("Access is denied") while another writer is publishing the
	// same content-addressed path. Retry briefly: once the destination holds exactly our bytes,
	// the publish has happened. Anything else is still an error after the last try (ERR-034).
	var renameErr error
	for attempt := 0; attempt < publishAttempts; attempt++ {
		if renameErr = os.Rename(tmp.Name(), path); renameErr == nil || publishedMatches(path, data) {
			return nil
		}
		time.Sleep(time.Duration(attempt+1) * 5 * time.Millisecond)
	}
	return fmt.Errorf("artifact publish: %w", renameErr)
}

// publishAttempts bounds the publish retry: 5 ms, 10 ms, ... 200 ms, about 4.1 s in total. About
// 1 s (20 attempts) was not enough with 16 writers under the full suite's load (ERR-044).
const publishAttempts = 40

// publishedMatches reports whether path exists and holds exactly data.
func publishedMatches(path string, data []byte) bool {
	got, err := os.ReadFile(path)
	return err == nil && bytes.Equal(got, data)
}

// Get returns the artifact bytes after verifying them against the stored digest.
func (s *Store) Get(ctx context.Context, projectID, id string) (Artifact, []byte, error) {
	var a Artifact
	err := s.Pool.QueryRow(ctx, `SELECT id, project_id, content_hash, media_type, size_bytes, availability
		FROM artifacts WHERE id = $1 AND project_id = $2`, id, projectID).
		Scan(&a.ID, &a.ProjectID, &a.ContentHash, &a.MediaType, &a.SizeBytes, &a.Availability)
	if errors.Is(err, pgx.ErrNoRows) {
		return Artifact{}, nil, ErrNotFound
	}
	if err != nil {
		return Artifact{}, nil, fmt.Errorf("artifact lookup: %w", err)
	}
	if a.Availability != "available" {
		return a, nil, ErrUnavailable
	}
	data, err := s.readVerified(a.ContentHash, a.SizeBytes)
	return a, data, err
}

func (s *Store) readVerified(hash string, size int64) ([]byte, error) {
	path, err := s.blobPath(hash)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%w: blob missing", ErrDigestMismatch)
	}
	if err != nil {
		return nil, fmt.Errorf("artifact open: %w", err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxBlobBytes+1))
	if err != nil {
		return nil, fmt.Errorf("artifact read: %w", err)
	}
	sum := sha256.Sum256(data)
	if "sha256:"+hex.EncodeToString(sum[:]) != hash || int64(len(data)) != size {
		return nil, ErrDigestMismatch // fail closed: never hand back unverified evidence (§33.18)
	}
	return data, nil
}

// Pin prevents expiry while holder (an investigation, manifest or verdict) references the artifact.
func (s *Store) Pin(ctx context.Context, artifactID, holderType, holderID string) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO artifact_pins (artifact_id, holder_type, holder_id) VALUES ($1, $2, $3)
		ON CONFLICT DO NOTHING`, artifactID, holderType, holderID)
	if err != nil {
		return fmt.Errorf("pin: %w", err)
	}
	return nil
}

// Unpin releases one holder's pin.
func (s *Store) Unpin(ctx context.Context, artifactID, holderType, holderID string) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM artifact_pins WHERE artifact_id = $1 AND holder_type = $2 AND holder_id = $3`,
		artifactID, holderType, holderID)
	return err
}

// Expire marks an unpinned artifact expired and deletes its blob if no other project shares it.
// The pin check and the update happen in one statement, so a concurrent Pin cannot slip between.
func (s *Store) Expire(ctx context.Context, projectID, id string) error {
	var hash string
	err := s.Pool.QueryRow(ctx, `UPDATE artifacts SET availability = 'expired', deletion_state = 'deleted'
		WHERE id = $1 AND project_id = $2
		  AND NOT EXISTS (SELECT 1 FROM artifact_pins WHERE artifact_id = $1)
		RETURNING content_hash`, id, projectID).Scan(&hash)
	if errors.Is(err, pgx.ErrNoRows) {
		var exists bool
		_ = s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM artifacts WHERE id = $1 AND project_id = $2)`, id, projectID).Scan(&exists)
		if exists {
			return ErrPinned
		}
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("expire: %w", err)
	}
	var shared bool
	if err := s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM artifacts WHERE content_hash = $1 AND availability = 'available')`,
		hash).Scan(&shared); err != nil {
		return err
	}
	if !shared {
		if path, err := s.blobPath(hash); err == nil {
			_ = os.Remove(path)
		}
	}
	return nil
}
