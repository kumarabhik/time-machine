package sandbox

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Cloner creates a fresh database per case and per repeat from a fixture template (§33.6), each
// with its own login role that can connect only to that database.
type Cloner struct {
	Admin    *pgxpool.Pool // superuser connection to the sandbox database server
	Template string        // e.g. payments_tpl_v1 (built by scripts/build_fixture_template.sh)
}

// Clone is one isolated database.
type Clone struct {
	Database string
	Role     string
	Password string
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand failure is unrecoverable
	}
	return hex.EncodeToString(b)
}

// exec builds a statement with PostgreSQL's own format() so identifiers (%I) and literals (%L)
// are always quoted by the server, never spliced by hand.
func (c *Cloner) exec(ctx context.Context, format string, args ...any) error {
	var stmt string
	if err := c.Admin.QueryRow(ctx, "SELECT format($1::text, VARIADIC $2::text[])", format, toStrings(args)).Scan(&stmt); err != nil {
		return fmt.Errorf("format: %w", err)
	}
	if _, err := c.Admin.Exec(ctx, stmt); err != nil {
		return fmt.Errorf("%s: %w", stmt[:min(len(stmt), 60)], err)
	}
	return nil
}

func toStrings(args []any) []string {
	out := make([]string, len(args))
	for i, a := range args {
		out[i] = fmt.Sprint(a)
	}
	return out
}

// Harden revokes PostgreSQL's default PUBLIC CONNECT on every non-run database (the admin
// database, postgres, template1 and fixture templates), so a run role reaches only its own clone.
// A run role that could connect to template1 could plant objects in every future database.
// Idempotent; called once at worker start (scripts/build_fixture_template.sh does the same).
func (c *Cloner) Harden(ctx context.Context) error {
	rows, err := c.Admin.Query(ctx, "SELECT datname FROM pg_database WHERE datname <> 'template0' AND datname NOT LIKE 'run\\_%'")
	if err != nil {
		return fmt.Errorf("%w: list databases: %v", ErrInfra, err)
	}
	var dbs []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return err
		}
		dbs = append(dbs, name)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, db := range dbs {
		if err := c.exec(ctx, "REVOKE CONNECT ON DATABASE %I FROM PUBLIC", db); err != nil {
			return fmt.Errorf("%w: harden %s: %v", ErrInfra, db, err)
		}
	}
	return nil
}

// New clones the template for runID. A template with a live connection cannot be cloned
// (scenario S17); that error is classified as infrastructure.
func (c *Cloner) New(ctx context.Context, runID string) (Clone, error) {
	cl := Clone{Database: "run_" + runID, Role: "run_" + runID, Password: randomHex(16)}
	steps := []struct {
		f    string
		args []any
	}{
		{"CREATE ROLE %I LOGIN PASSWORD %L IN ROLE app CONNECTION LIMIT 20", []any{cl.Role, cl.Password}},
		{"ALTER ROLE %I SET statement_timeout = '5s'", []any{cl.Role}},
		{"ALTER ROLE %I SET idle_in_transaction_session_timeout = '10s'", []any{cl.Role}},
		{"CREATE DATABASE %I TEMPLATE %I", []any{cl.Database, c.Template}},
		{"REVOKE CONNECT ON DATABASE %I FROM PUBLIC", []any{cl.Database}},
		{"GRANT CONNECT ON DATABASE %I TO %I, inspector", []any{cl.Database, cl.Role}},
	}
	for _, s := range steps {
		if err := c.exec(ctx, s.f, s.args...); err != nil {
			_ = c.Drop(context.WithoutCancel(ctx), cl)
			return Clone{}, fmt.Errorf("%w: clone %s: %v", ErrInfra, cl.Database, err)
		}
	}
	return cl, nil
}

// Swap gives a reused sandbox the next case's database (S09, design §35.2 rule 2, DEC-048):
// fresh, a never-used clone, takes over slot's database name, and slot's role is the only run
// role that can connect to it. Dropping slot's database terminates every connection to it, so
// the app cannot read a previous case's rows. fresh's role is removed. A missing fresh clone is
// detected before anything is dropped. Every failure is ErrInfra: never a case result.
func (c *Cloner) Swap(ctx context.Context, slot, fresh Clone) error {
	var exists bool
	if err := c.Admin.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)", fresh.Database).Scan(&exists); err != nil {
		return fmt.Errorf("%w: swap: look up %s: %v", ErrInfra, fresh.Database, err)
	}
	if !exists {
		return fmt.Errorf("%w: swap: clone %s does not exist", ErrInfra, fresh.Database)
	}
	steps := []struct {
		f    string
		args []any
	}{
		{"DROP DATABASE %I WITH (FORCE)", []any{slot.Database}},
		{"ALTER DATABASE %I RENAME TO %I", []any{fresh.Database, slot.Database}},
		{"REVOKE CONNECT ON DATABASE %I FROM %I", []any{slot.Database, fresh.Role}},
		{"GRANT CONNECT ON DATABASE %I TO %I, inspector", []any{slot.Database, slot.Role}},
		{"DROP ROLE IF EXISTS %I", []any{fresh.Role}},
	}
	for _, s := range steps {
		if err := c.exec(ctx, s.f, s.args...); err != nil {
			return fmt.Errorf("%w: swap %s into %s: %v", ErrInfra, fresh.Database, slot.Database, err)
		}
	}
	return nil
}

// Drop removes the clone and its role (idempotent).
func (c *Cloner) Drop(ctx context.Context, cl Clone) error {
	if err := c.exec(ctx, "DROP DATABASE IF EXISTS %I WITH (FORCE)", cl.Database); err != nil {
		return err
	}
	return c.exec(ctx, "DROP ROLE IF EXISTS %I", cl.Role)
}
