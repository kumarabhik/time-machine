package sandbox

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Set TM_SANDBOX_DATABASE_URL to the sandbox server's superuser URL; skipped otherwise.
func swapCloner(t *testing.T) (*Cloner, string) {
	t.Helper()
	raw := os.Getenv("TM_SANDBOX_DATABASE_URL")
	if raw == "" {
		t.Skip("TM_SANDBOX_DATABASE_URL not set")
	}
	pool, err := pgxpool.New(context.Background(), raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return &Cloner{Admin: pool, Template: "payments_tpl_v1"}, raw
}

// asRole is a connection string for cl's own login role, on the same server.
func asRole(t *testing.T, admin string, cl Clone) string {
	t.Helper()
	u, err := url.Parse(admin)
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword(cl.Role, cl.Password)
	u.Path = "/" + cl.Database
	return u.String()
}

func count(t *testing.T, conn *pgx.Conn, q string) int {
	t.Helper()
	var n int
	if err := conn.QueryRow(context.Background(), q).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// S09 (DEC-038, DEC-048, design §35.2 rule 2): the next case gets a fresh clone under the slot's
// fixed database name. The previous case's rows are gone, the app's old connections are dead,
// and the slot's own role reconnects; the fresh clone's name and role no longer exist.
func TestSwapGivesTheSlotAFreshCloneUnderItsName(t *testing.T) {
	c, admin := swapCloner(t)
	ctx := context.Background()
	slot, err := c.New(ctx, "s09t_slot_g1")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Drop(context.Background(), slot) })
	fresh, err := c.New(ctx, "s09t_f1_g1")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Drop(context.Background(), fresh) })

	app, err := pgx.Connect(ctx, asRole(t, admin, slot))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close(ctx)
	template := count(t, app, "SELECT count(*) FROM customers")
	if _, err := app.Exec(ctx, "INSERT INTO customers (id, name, status) VALUES ('cus_s09t', 'case A', 'active')"); err != nil {
		t.Fatal(err)
	}

	trash := "run_s09t_slott1_g1"
	t.Cleanup(func() { _ = c.DropDatabase(context.Background(), trash) })
	if err := c.Swap(ctx, slot, fresh, trash); err != nil {
		t.Fatalf("swap: %v", err)
	}

	if _, err := app.Exec(ctx, "SELECT 1"); err == nil {
		t.Fatal("the app's connection to the old database must be dead after the swap")
	}
	again, err := pgx.Connect(ctx, asRole(t, admin, slot))
	if err != nil {
		t.Fatalf("the slot role must reach the fresh database under the slot name: %v", err)
	}
	defer again.Close(ctx)
	if n := count(t, again, "SELECT count(*) FROM customers"); n != template {
		t.Fatalf("customers = %d after the swap, want the template's %d (case A's row must be gone)", n, template)
	}
	if n := count(t, again, "SELECT count(*) FROM customers WHERE id = 'cus_s09t'"); n != 0 {
		t.Fatal("case A's row leaked into the next case")
	}
	var dbs, roles int
	if err := c.Admin.QueryRow(ctx, "SELECT count(*) FROM pg_database WHERE datname = $1", fresh.Database).Scan(&dbs); err != nil {
		t.Fatal(err)
	}
	if err := c.Admin.QueryRow(ctx, "SELECT count(*) FROM pg_roles WHERE rolname = $1", fresh.Role).Scan(&roles); err != nil {
		t.Fatal(err)
	}
	if dbs != 0 || roles != 0 {
		t.Fatalf("the fresh clone's name (%d) and role (%d) must be gone", dbs, roles)
	}
	if _, err := pgx.Connect(ctx, asRole(t, admin, Clone{Database: slot.Database, Role: fresh.Role, Password: fresh.Password})); err == nil {
		t.Fatal("the fresh clone's old role must not reach the slot database")
	}
	// The used database waits under its trash name for a background drop; the slot role cannot
	// reach it, and DropDatabase removes it.
	if _, err := pgx.Connect(ctx, asRole(t, admin, Clone{Database: trash, Role: slot.Role, Password: slot.Password})); err == nil {
		t.Fatal("the slot role must not reach the previous case's database")
	}
	if err := c.DropDatabase(ctx, trash); err != nil {
		t.Fatal(err)
	}
	if err := c.Admin.QueryRow(ctx, "SELECT count(*) FROM pg_database WHERE datname = $1", trash).Scan(&dbs); err != nil || dbs != 0 {
		t.Fatalf("trash database still there (%d, %v)", dbs, err)
	}
}

// A swap that cannot finish is infrastructure, never a case result, and a missing fresh clone is
// found before anything is dropped, so the slot keeps its database.
func TestSwapWithAMissingCloneIsInfraAndKeepsTheSlot(t *testing.T) {
	c, admin := swapCloner(t)
	ctx := context.Background()
	slot, err := c.New(ctx, "s09t_slot_g2")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Drop(context.Background(), slot) })
	missing := Clone{Database: "run_s09t_nope_g2", Role: "run_s09t_nope_g2"}

	err = c.Swap(ctx, slot, missing, "run_s09t_slott2_g2")
	if !errors.Is(err, ErrInfra) {
		t.Fatalf("swap with a missing clone = %v, want ErrInfra", err)
	}
	conn, err := pgx.Connect(ctx, asRole(t, admin, slot))
	if err != nil {
		t.Fatalf("the slot database must survive a refused swap: %v", err)
	}
	defer conn.Close(ctx)
	if n := count(t, conn, "SELECT count(*) FROM customers"); n == 0 {
		t.Fatal(fmt.Sprint("slot database is empty: ", n))
	}
}
