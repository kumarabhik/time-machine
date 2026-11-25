package inspector

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/sandbox"
)

// Needs the sandbox database server with the fixture template (scripts/build_fixture_template.sh).
// TM_SANDBOX_DATABASE_URL is the superuser URL; skipped when unset.

var tables = []string{"customers", "accounts", "payments", "refunds", "ledger_entries"}

func setup(t *testing.T) (Inspector, sandbox.Clone, *pgx.Conn) {
	t.Helper()
	adminURL := os.Getenv("TM_SANDBOX_DATABASE_URL")
	if adminURL == "" {
		t.Skip("TM_SANDBOX_DATABASE_URL not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	pool, err := pgxpool.New(ctx, adminURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	cloner := &sandbox.Cloner{Admin: pool, Template: "payments_tpl_v1"}
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	clone, err := cloner.New(ctx, "insp_"+hex.EncodeToString(b))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := cloner.Drop(context.Background(), clone); err != nil {
			t.Errorf("drop clone: %v", err)
		}
	})

	// The writer stands in for the app: the clone's own run role.
	cfg, err := pgx.ParseConfig(adminURL)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Database, cfg.User, cfg.Password = clone.Database, clone.Role, clone.Password
	writer, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { writer.Close(context.Background()) })

	base := os.Getenv("TM_INSPECTOR_DATABASE_URL")
	if base == "" {
		base = "postgres://inspector:inspector@127.0.0.1:55433/sandbox?sslmode=disable"
	}
	return Inspector{BaseURL: base}, clone, writer
}

func TestInspectorDiffsAppWrites(t *testing.T) {
	in, clone, app := setup(t)
	ctx := context.Background()

	before, err := in.Snapshot(ctx, clone.Database, tables)
	if err != nil {
		t.Fatal(err)
	}
	acc, ok := before.Table("accounts")
	if !ok || len(acc.Rows) == 0 || acc.PrimaryKey[0] != "id" {
		t.Fatalf("accounts snapshot = %+v", acc)
	}

	// A double credit: what the refund bug does to the payer's account.
	for _, stmt := range []string{
		`UPDATE accounts SET balance = balance + 250 WHERE id = 'acc_p1'`,
		`INSERT INTO ledger_entries (id, ref_type, ref_id, account, amount) VALUES ('le_t1', 'refund', 'ref_t1', 'acc_p1', 250)`,
		`DELETE FROM accounts WHERE id = 'acc_closed'`,
	} {
		if _, err := app.Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}

	after, err := in.Snapshot(ctx, clone.Database, tables)
	if err != nil {
		t.Fatal(err)
	}
	d, err := Compare(before, after)
	if err != nil {
		t.Fatal(err)
	}
	accDiff, _ := d.Table("accounts")
	if len(accDiff.Updated) != 1 || accDiff.Updated[0].Key != "acc_p1" {
		t.Fatalf("accounts updated = %+v", accDiff.Updated)
	}
	if delta, ok := accDiff.Updated[0].Columns[0].IntDelta(); !ok || delta != 250 {
		t.Errorf("balance delta = %d, %v; want 250", delta, ok)
	}
	if len(accDiff.Deleted) != 1 || accDiff.Deleted[0].Key != "acc_closed" {
		t.Errorf("accounts deleted = %+v", accDiff.Deleted)
	}
	led, _ := d.Table("ledger_entries")
	if len(led.Inserted) != 1 || led.Inserted[0].After["amount"] != json.Number("250") {
		t.Errorf("ledger inserted = %+v", led.Inserted)
	}
	for _, name := range []string{"customers", "payments", "refunds"} {
		if td, _ := d.Table(name); !td.Unchanged() {
			t.Errorf("%s changed: %+v", name, td)
		}
	}
}

func TestInspectorIsReadOnly(t *testing.T) {
	in, clone, _ := setup(t)
	ctx := context.Background()
	conn, err := in.Connect(ctx, clone.Database)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `UPDATE accounts SET balance = 0`); err == nil {
		t.Fatal("inspector role could write to the clone")
	}
}

func TestInspectorFailsClosed(t *testing.T) {
	in, clone, _ := setup(t)
	ctx := context.Background()
	cases := map[string][]string{
		"unknown table":   {"accounts", "no_such_table"},
		"injection-shape": {`accounts; DROP TABLE accounts`},
	}
	for name, tbls := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := in.Snapshot(ctx, clone.Database, tbls); !errors.Is(err, ErrInspect) {
				t.Fatalf("err = %v, want ErrInspect", err)
			}
		})
	}
	if _, err := in.Snapshot(ctx, "run_does_not_exist", tables); !errors.Is(err, ErrInspect) {
		t.Fatalf("missing database: err = %v, want ErrInspect", err)
	}
}
