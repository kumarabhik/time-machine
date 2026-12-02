// Package auth resolves bearer tokens to principals. Tokens are stored only as SHA-256 hashes.
package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Token kinds.
const (
	KindIngest = "ingest"
	KindAdmin  = "admin"
	KindGuest  = "guest"
)

// Principal is the authenticated caller.
type Principal struct {
	TokenID   string
	ProjectID string
	// OrganizationID owns ProjectID; it is the tenant boundary (P2-21).
	OrganizationID string
	UserID         string // empty for ingest tokens
	Kind           string
	// Role and CanCreatePR decide what the caller may do (Can, design §18.2, P2-21).
	Role        Role
	CanCreatePR bool
}

type ctxKey struct{}

// WithPrincipal stores p in ctx.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, ctxKey{}, p)
}

// FromContext returns the principal, if any.
func FromContext(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(ctxKey{}).(Principal)
	return p, ok
}

// HashToken returns the stored form of a token.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// ErrUnknownToken means the token is missing, unknown or revoked.
var ErrUnknownToken = errors.New("auth: unknown or revoked token")

// Resolver looks tokens up in api_tokens.
type Resolver struct{ Pool *pgxpool.Pool }

// Resolve returns the principal for a raw token.
func (r *Resolver) Resolve(ctx context.Context, token string) (Principal, error) {
	if token == "" {
		return Principal{}, ErrUnknownToken
	}
	var p Principal
	var user, role *string
	var canPR *bool
	// The role is the user's membership in the organization that owns the token's project
	// (P2-21). No membership there: no role (fail closed).
	err := r.Pool.QueryRow(ctx, `SELECT t.id, t.project_id, pr.organization_id, t.user_id, t.kind, m.role, m.can_create_pr FROM api_tokens t
		JOIN projects pr ON pr.id = t.project_id
		LEFT JOIN memberships m ON m.organization_id = pr.organization_id AND m.user_id = t.user_id
		WHERE t.token_hash = $1 AND t.revoked_at IS NULL`, HashToken(token)).Scan(&p.TokenID, &p.ProjectID, &p.OrganizationID, &user, &p.Kind, &role, &canPR)
	if errors.Is(err, pgx.ErrNoRows) {
		return Principal{}, ErrUnknownToken
	}
	if err != nil {
		return Principal{}, fmt.Errorf("resolve token: %w", err)
	}
	if user != nil {
		p.UserID = *user
	}
	// Guests and ingest tokens have no role: Can treats them by kind.
	if role != nil && p.Kind == KindAdmin {
		switch r := Role(*role); r {
		case RoleViewer, RoleDeveloper, RoleAdmin:
			p.Role = r
			p.CanCreatePR = canPR != nil && *canPR
		}
	}
	return p, nil
}

// BearerToken extracts the token from "Authorization: Bearer <token>".
func BearerToken(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

// Middleware attaches the principal for a valid bearer token. It never rejects: whether a route
// needs a principal, and of which kind, is decided by the OpenAPI security requirements.
func Middleware(res *Resolver) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if tok := BearerToken(r); tok != "" {
				if p, err := res.Resolve(r.Context(), tok); err == nil {
					r = r.WithContext(WithPrincipal(r.Context(), p))
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// SchemeAllows maps OpenAPI security scheme names to the token kinds they accept.
func SchemeAllows(scheme string, kind string) bool {
	switch scheme {
	case "ingestToken":
		return kind == KindIngest
	case "bearerAuth":
		return kind == KindAdmin || kind == KindGuest
	default:
		return false
	}
}
