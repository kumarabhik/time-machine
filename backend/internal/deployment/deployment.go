// Package deployment maps deployments to the exact commit and image they ran (design doc §6.2,
// roadmap I06). Every request must be attributable to the deployment actually serving it.
package deployment

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/project"
	"timemachine/backend/internal/storage"
)

// Registration is an incoming deployment record.
type Registration struct {
	ExternalID  string
	Service     string
	Environment string
	CommitSHA   string
	ImageDigest *string
	ConfigRef   *string
	DeployedAt  time.Time
}

// Deployment is a stored deployment.
type Deployment struct {
	ID string
	Registration
}

// Errors returned by Register.
var (
	ErrUnknownService = errors.New("deployment: service is not registered")
	ErrConflict       = errors.New("deployment: same deployment_id already registered with different content")
)

// Service registers deployments.
type Service struct{ Pool *pgxpool.Pool }

// Register stores a deployment. created is false when an identical registration already existed
// (idempotent retry). A different commit, image, config or time for the same id is ErrConflict.
func (s *Service) Register(ctx context.Context, projectID string, reg Registration) (d Deployment, created bool, err error) {
	serviceID := project.ServiceID(reg.Service)
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM services WHERE id = $1 AND project_id = $2)`,
			serviceID, projectID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return ErrUnknownService
		}

		id := storage.StableID("dep", serviceID, reg.ExternalID)
		tag, err := tx.Exec(ctx, `INSERT INTO deployments
			(id, project_id, service_id, external_id, commit_sha, commit_id, image_digest, config_ref, environment, deployed_at)
			VALUES ($1, $2, $3, $4, $5,
			        (SELECT c.id FROM commits c JOIN services s ON s.repository_id = c.repository_id WHERE s.id = $3 AND c.sha = $5),
			        $6, $7, $8, $9)
			ON CONFLICT (service_id, external_id) DO NOTHING`,
			id, projectID, serviceID, reg.ExternalID, reg.CommitSHA, reg.ImageDigest, reg.ConfigRef, reg.Environment, reg.DeployedAt)
		if err != nil {
			return fmt.Errorf("insert deployment: %w", err)
		}
		if tag.RowsAffected() == 1 {
			d, created = Deployment{ID: id, Registration: reg}, true
			return nil
		}

		var existing Deployment
		if err := tx.QueryRow(ctx, `SELECT id, external_id, environment, commit_sha, image_digest, config_ref, deployed_at
			FROM deployments WHERE service_id = $1 AND external_id = $2`, serviceID, reg.ExternalID).
			Scan(&existing.ID, &existing.ExternalID, &existing.Environment, &existing.CommitSHA,
				&existing.ImageDigest, &existing.ConfigRef, &existing.DeployedAt); err != nil {
			return fmt.Errorf("load existing deployment: %w", err)
		}
		existing.Service = reg.Service
		if !same(existing.Registration, reg) {
			return ErrConflict
		}
		d = existing
		return nil
	})
	return d, created, err
}

func same(a, b Registration) bool {
	return a.ExternalID == b.ExternalID && a.Environment == b.Environment && a.CommitSHA == b.CommitSHA &&
		eqPtr(a.ImageDigest, b.ImageDigest) && eqPtr(a.ConfigRef, b.ConfigRef) && a.DeployedAt.Equal(b.DeployedAt)
}

func eqPtr(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
