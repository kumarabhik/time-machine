// Package inspector is the trusted DB row inspector (design doc §33.7, roadmap R02). It reads
// the declared tables of a run's database clone from the worker host, with its own read-only
// role, and reports a row-level diff by primary key and column. Nothing the accused app says
// about its own writes is used.
package inspector

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"reflect"
	"sort"
)

// Row is one table row as JSON values (numbers are json.Number, so large integers stay exact).
type Row map[string]any

// TableSnapshot is every row of one table, keyed by its primary key.
type TableSnapshot struct {
	Table      string
	PrimaryKey []string
	Rows       map[string]Row
}

// Snapshot is a consistent read of the declared tables, in declaration order.
type Snapshot struct {
	Tables []TableSnapshot
}

// Table returns the snapshot of one table.
func (s Snapshot) Table(name string) (TableSnapshot, bool) {
	for _, t := range s.Tables {
		if t.Table == name {
			return t, true
		}
	}
	return TableSnapshot{}, false
}

// ChangeKind says what happened to a row.
type ChangeKind string

const (
	Inserted ChangeKind = "INSERTED"
	Updated  ChangeKind = "UPDATED"
	Deleted  ChangeKind = "DELETED"
)

// ColumnChange is one column whose value differs.
type ColumnChange struct {
	Column string
	Before any // nil when the column did not exist before
	After  any // nil when the column no longer exists
}

// IntDelta returns After-Before for integer columns (money is integer minor units).
func (c ColumnChange) IntDelta() (int64, bool) {
	b, ok1 := asInt(c.Before)
	a, ok2 := asInt(c.After)
	if !ok1 || !ok2 {
		return 0, false
	}
	d := new(big.Int).Sub(a, b)
	if !d.IsInt64() {
		return 0, false
	}
	return d.Int64(), true
}

func asInt(v any) (*big.Int, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return nil, false
	}
	i, ok := new(big.Int).SetString(string(n), 10)
	return i, ok
}

// RowChange is one inserted, updated or deleted row.
type RowChange struct {
	Table   string
	Key     string
	Kind    ChangeKind
	Before  Row            // nil for INSERTED
	After   Row            // nil for DELETED
	Columns []ColumnChange // UPDATED only, sorted by column
}

// TableDiff is every change in one table, each list sorted by key.
type TableDiff struct {
	Table      string
	PrimaryKey []string
	Inserted   []RowChange
	Updated    []RowChange
	Deleted    []RowChange
}

// Unchanged reports whether the table has no inserted, updated or deleted rows.
func (t TableDiff) Unchanged() bool {
	return len(t.Inserted) == 0 && len(t.Updated) == 0 && len(t.Deleted) == 0
}

// Diff is the row-level difference between two snapshots of the same tables.
type Diff struct {
	Tables []TableDiff
}

// Table returns the diff of one table.
func (d Diff) Table(name string) (TableDiff, bool) {
	for _, t := range d.Tables {
		if t.Table == name {
			return t, true
		}
	}
	return TableDiff{}, false
}

// ErrIncomparable means two snapshots don't cover the same tables and keys. The Judge must treat
// it as ERROR, never as "nothing changed" (§33.2 fail closed).
var ErrIncomparable = errors.New("inspector: snapshots are not comparable")

// Compare diffs two snapshots of the same tables.
func Compare(before, after Snapshot) (Diff, error) {
	if len(before.Tables) != len(after.Tables) {
		return Diff{}, fmt.Errorf("%w: %d tables before, %d after", ErrIncomparable, len(before.Tables), len(after.Tables))
	}
	var d Diff
	for i, b := range before.Tables {
		a := after.Tables[i]
		if a.Table != b.Table || !reflect.DeepEqual(a.PrimaryKey, b.PrimaryKey) {
			return Diff{}, fmt.Errorf("%w: table %d is %s%v before and %s%v after", ErrIncomparable, i, b.Table, b.PrimaryKey, a.Table, a.PrimaryKey)
		}
		d.Tables = append(d.Tables, compareTable(b, a))
	}
	return d, nil
}

func compareTable(b, a TableSnapshot) TableDiff {
	td := TableDiff{Table: b.Table, PrimaryKey: b.PrimaryKey}
	for _, k := range sortedKeys(b.Rows) {
		br := b.Rows[k]
		ar, ok := a.Rows[k]
		if !ok {
			td.Deleted = append(td.Deleted, RowChange{Table: b.Table, Key: k, Kind: Deleted, Before: br})
			continue
		}
		if cols := compareRow(br, ar); len(cols) > 0 {
			td.Updated = append(td.Updated, RowChange{Table: b.Table, Key: k, Kind: Updated, Before: br, After: ar, Columns: cols})
		}
	}
	for _, k := range sortedKeys(a.Rows) {
		if _, ok := b.Rows[k]; !ok {
			td.Inserted = append(td.Inserted, RowChange{Table: b.Table, Key: k, Kind: Inserted, After: a.Rows[k]})
		}
	}
	return td
}

func compareRow(b, a Row) []ColumnChange {
	names := map[string]bool{}
	for c := range b {
		names[c] = true
	}
	for c := range a {
		names[c] = true
	}
	var out []ColumnChange
	for _, c := range sortedKeys(names) {
		bv, bok := b[c]
		av, aok := a[c]
		if bok != aok || !reflect.DeepEqual(bv, av) {
			out = append(out, ColumnChange{Column: c, Before: bv, After: av})
		}
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// rowKey is the primary-key value: the plain value for a one-column key, a JSON array otherwise.
func rowKey(r Row, pk []string) (string, error) {
	vals := make([]any, len(pk))
	for i, c := range pk {
		v, ok := r[c]
		if !ok || v == nil {
			return "", fmt.Errorf("inspector: primary key column %s is missing or NULL", c)
		}
		vals[i] = v
	}
	if len(vals) == 1 {
		if s, ok := vals[0].(string); ok {
			return s, nil
		}
	}
	b, err := json.Marshal(vals)
	if err != nil {
		return "", err
	}
	if len(vals) == 1 {
		return string(b[1 : len(b)-1]), nil
	}
	return string(b), nil
}
