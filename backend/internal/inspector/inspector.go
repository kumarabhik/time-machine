package inspector

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"

	"github.com/jackc/pgx/v5"
)

// MaxRowsPerTable bounds a snapshot. Demo fixtures hold tens of rows; a table past the bound is
// an error, not a truncated (and therefore wrong) diff.
const MaxRowsPerTable = 10000

// ErrInspect is any failure to observe the database. The Judge treats it as ERROR.
var ErrInspect = errors.New("inspector: cannot observe database")

// Inspector connects to run clones with the read-only inspector role (§33.7). Its credentials
// are never given to the guest.
type Inspector struct {
	// BaseURL is the inspector role's URL on the sandbox server; the database name is replaced
	// with the clone's, e.g. postgres://inspector:inspector@127.0.0.1:55433/sandbox.
	BaseURL string
}

// Connect opens a connection to one clone.
func (in Inspector) Connect(ctx context.Context, database string) (*pgx.Conn, error) {
	cfg, err := pgx.ParseConfig(in.BaseURL)
	if err != nil {
		return nil, fmt.Errorf("%w: config: %v", ErrInspect, err)
	}
	cfg.Database = database
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("%w: connect %s: %v", ErrInspect, database, err)
	}
	return conn, nil
}

// Snapshot reads tables from one clone.
func (in Inspector) Snapshot(ctx context.Context, database string, tables []string) (Snapshot, error) {
	conn, err := in.Connect(ctx, database)
	if err != nil {
		return Snapshot{}, err
	}
	defer conn.Close(context.WithoutCancel(ctx))
	return Take(ctx, conn, tables)
}

var tableName = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)

func validTable(name string) bool { return tableName.MatchString(name) }

// Take reads every declared table in one read-only REPEATABLE READ transaction, so all tables
// come from the same instant.
func Take(ctx context.Context, conn *pgx.Conn, tables []string) (Snapshot, error) {
	for _, t := range tables {
		if !validTable(t) {
			return Snapshot{}, fmt.Errorf("%w: invalid table name %q", ErrInspect, t)
		}
	}
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return Snapshot{}, fmt.Errorf("%w: begin: %v", ErrInspect, err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	var s Snapshot
	for _, t := range tables {
		ts, err := takeTable(ctx, tx, t)
		if err != nil {
			return Snapshot{}, err
		}
		s.Tables = append(s.Tables, ts)
	}
	return s, nil
}

func takeTable(ctx context.Context, tx pgx.Tx, table string) (TableSnapshot, error) {
	ident := pgx.Identifier{"public", table}.Sanitize()
	ts := TableSnapshot{Table: table, Rows: map[string]Row{}}

	// Primary-key columns in key order. A table without one can't be diffed by row identity.
	rows, err := tx.Query(ctx, `
		SELECT a.attname
		FROM pg_index i
		JOIN LATERAL unnest(i.indkey::int2[]) WITH ORDINALITY AS k(attnum, ord) ON true
		JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = k.attnum
		WHERE i.indrelid = to_regclass($1) AND i.indisprimary
		ORDER BY k.ord`, ident)
	if err != nil {
		return ts, fmt.Errorf("%w: primary key of %s: %v", ErrInspect, table, err)
	}
	ts.PrimaryKey, err = pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return ts, fmt.Errorf("%w: primary key of %s: %v", ErrInspect, table, err)
	}
	if len(ts.PrimaryKey) == 0 {
		return ts, fmt.Errorf("%w: table %s does not exist or has no primary key", ErrInspect, table)
	}

	rows, err = tx.Query(ctx, fmt.Sprintf("SELECT to_jsonb(t)::text FROM %s t LIMIT %d", ident, MaxRowsPerTable+1))
	if err != nil {
		return ts, fmt.Errorf("%w: read %s: %v", ErrInspect, table, err)
	}
	raws, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return ts, fmt.Errorf("%w: read %s: %v", ErrInspect, table, err)
	}
	if len(raws) > MaxRowsPerTable {
		return ts, fmt.Errorf("%w: %s has more than %d rows", ErrInspect, table, MaxRowsPerTable)
	}
	for _, raw := range raws {
		dec := json.NewDecoder(bytes.NewReader([]byte(raw)))
		dec.UseNumber()
		var r Row
		if err := dec.Decode(&r); err != nil {
			return ts, fmt.Errorf("%w: decode %s row: %v", ErrInspect, table, err)
		}
		k, err := rowKey(r, ts.PrimaryKey)
		if err != nil {
			return ts, fmt.Errorf("%w: %s: %v", ErrInspect, table, err)
		}
		ts.Rows[k] = r
	}
	return ts, nil
}
