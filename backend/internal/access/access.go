// Package access manages organization memberships (design §8, §18.2, P2-21). Every change keeps
// at least one admin in the organization, so nobody can lock the organization out.
package access

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/auth"
)

var (
	// ErrNotFound means the user, or the membership, does not exist.
	ErrNotFound = errors.New("access: not found")
	// ErrLastAdmin means the change would leave the organization without an admin.
	ErrLastAdmin = errors.New("access: the organization must keep at least one admin")
)

// Member is one membership.
type Member struct {
	UserID, Email, Name string
	Role                auth.Role
	CanCreatePR         bool
}

// Service reads and changes memberships.
type Service struct{ Pool *pgxpool.Pool }

// List returns the organization's members, by user ID.
func (s *Service) List(ctx context.Context, org string) ([]Member, error) {
	rows, err := s.Pool.Query(ctx, `SELECT u.id, u.email, u.name, m.role, m.can_create_pr FROM memberships m
		JOIN users u ON u.id = m.user_id WHERE m.organization_id = $1 ORDER BY u.id`, org)
	if err != nil {
		return nil, fmt.Errorf("access: list: %w", err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Member, error) {
		var m Member
		err := r.Scan(&m.UserID, &m.Email, &m.Name, &m.Role, &m.CanCreatePR)
		return m, err
	})
}

// lockAdmins serializes membership changes of one organization, so two concurrent demotions
// cannot both see a second admin.
func lockAdmins(ctx context.Context, tx pgx.Tx, org string) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('memberships:' || $1, 0))`, org)
	return err
}

// otherAdmins counts the organization's admins other than user.
func otherAdmins(ctx context.Context, tx pgx.Tx, org, user string) (int, error) {
	var n int
	err := tx.QueryRow(ctx, `SELECT count(*) FROM memberships WHERE organization_id = $1 AND role = 'admin' AND user_id <> $2`, org, user).Scan(&n)
	return n, err
}

// Set adds an existing user to the organization or changes its role and PR grant.
func (s *Service) Set(ctx context.Context, org, user string, role auth.Role, canCreatePR bool) (Member, error) {
	var m Member
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := lockAdmins(ctx, tx, org); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT id, email, name FROM users WHERE id = $1`, user).Scan(&m.UserID, &m.Email, &m.Name); errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if role != auth.RoleAdmin {
			var current string
			err := tx.QueryRow(ctx, `SELECT role FROM memberships WHERE organization_id = $1 AND user_id = $2`, org, user).Scan(&current)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			if current == string(auth.RoleAdmin) {
				n, err := otherAdmins(ctx, tx, org, user)
				if err != nil {
					return err
				}
				if n == 0 {
					return ErrLastAdmin
				}
			}
		}
		_, err := tx.Exec(ctx, `INSERT INTO memberships (organization_id, user_id, role, can_create_pr) VALUES ($1, $2, $3, $4)
			ON CONFLICT (organization_id, user_id) DO UPDATE SET role = EXCLUDED.role, can_create_pr = EXCLUDED.can_create_pr`,
			org, user, string(role), canCreatePR)
		m.Role, m.CanCreatePR = role, canCreatePR
		return err
	})
	if err != nil && !errors.Is(err, ErrNotFound) && !errors.Is(err, ErrLastAdmin) {
		return Member{}, fmt.Errorf("access: set: %w", err)
	}
	return m, err
}

// Remove deletes a membership.
func (s *Service) Remove(ctx context.Context, org, user string) error {
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := lockAdmins(ctx, tx, org); err != nil {
			return err
		}
		var role string
		if err := tx.QueryRow(ctx, `SELECT role FROM memberships WHERE organization_id = $1 AND user_id = $2`, org, user).Scan(&role); errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if role == string(auth.RoleAdmin) {
			n, err := otherAdmins(ctx, tx, org, user)
			if err != nil {
				return err
			}
			if n == 0 {
				return ErrLastAdmin
			}
		}
		_, err := tx.Exec(ctx, `DELETE FROM memberships WHERE organization_id = $1 AND user_id = $2`, org, user)
		return err
	})
	if err != nil && !errors.Is(err, ErrNotFound) && !errors.Is(err, ErrLastAdmin) {
		return fmt.Errorf("access: remove: %w", err)
	}
	return err
}
