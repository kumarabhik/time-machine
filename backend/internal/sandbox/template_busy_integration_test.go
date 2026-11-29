package sandbox

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
)

// S17 (design §33.19): a template database with a live connection cannot be cloned. The failure
// is classified as infrastructure (never a case result) and leaves no clone and no role behind.
// The shared fixture template is never touched: the test builds its own throwaway template.
func TestCloneOfATemplateWithAConnectionIsInfraAndLeavesNothing(t *testing.T) {
	c, raw := swapCloner(t)
	ctx := context.Background()
	name := "tpl_s17_" + randomHex(4)
	if _, err := c.Admin.Exec(ctx, `CREATE DATABASE `+pgx.Identifier{name}.Sanitize()+` TEMPLATE `+pgx.Identifier{c.Template}.Sanitize()); err != nil {
		t.Fatalf("create throwaway template: %v", err)
	}
	t.Cleanup(func() {
		_, _ = c.Admin.Exec(context.Background(), `DROP DATABASE IF EXISTS `+pgx.Identifier{name}.Sanitize()+` WITH (FORCE)`)
	})

	cfg, err := pgx.ParseConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Database = name
	held, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("hold a connection on the template: %v", err)
	}
	defer held.Close(ctx)

	busy := &Cloner{Admin: c.Admin, Template: name}
	runID := "s17_" + randomHex(4)
	_, err = busy.New(ctx, runID)
	if err == nil {
		t.Fatal("cloning a template that has a live connection succeeded")
	}
	if !errors.Is(err, ErrInfra) {
		t.Fatalf("error %v is not classified ErrInfra", err)
	}

	var dbs, roles int
	if err := c.Admin.QueryRow(ctx, `SELECT count(*) FROM pg_database WHERE datname = $1`, "run_"+runID).Scan(&dbs); err != nil {
		t.Fatal(err)
	}
	if err := c.Admin.QueryRow(ctx, `SELECT count(*) FROM pg_roles WHERE rolname = $1`, "run_"+runID).Scan(&roles); err != nil {
		t.Fatal(err)
	}
	if dbs != 0 || roles != 0 {
		t.Errorf("left behind: %d database(s), %d role(s) named run_%s", dbs, roles, runID)
	}

	// With the connection gone the same template clones fine, so the failure was the connection.
	held.Close(ctx)
	cl, err := busy.New(ctx, runID)
	if err != nil {
		t.Fatalf("clone after the connection closed: %v", err)
	}
	if err := c.Drop(ctx, cl); err != nil {
		t.Errorf("drop: %v", err)
	}
}
