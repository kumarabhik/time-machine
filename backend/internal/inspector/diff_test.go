package inspector

import (
	"encoding/json"
	"errors"
	"testing"
)

func snap(tables ...TableSnapshot) Snapshot { return Snapshot{Tables: tables} }

func accounts(rows map[string]Row) TableSnapshot {
	return TableSnapshot{Table: "accounts", PrimaryKey: []string{"id"}, Rows: rows}
}

func TestCompareRowChanges(t *testing.T) {
	before := snap(accounts(map[string]Row{
		"acc_1": {"id": "acc_1", "balance": json.Number("1000"), "customer_id": "cus_1"},
		"acc_2": {"id": "acc_2", "balance": json.Number("50"), "customer_id": "cus_2"},
		"acc_3": {"id": "acc_3", "balance": json.Number("0"), "customer_id": "cus_3"},
	}))
	after := snap(accounts(map[string]Row{
		"acc_1": {"id": "acc_1", "balance": json.Number("1500"), "customer_id": "cus_1"},
		"acc_2": {"id": "acc_2", "balance": json.Number("50"), "customer_id": "cus_2"},
		"acc_4": {"id": "acc_4", "balance": json.Number("7"), "customer_id": "cus_4"},
	}))
	d, err := Compare(before, after)
	if err != nil {
		t.Fatal(err)
	}
	td, ok := d.Table("accounts")
	if !ok {
		t.Fatal("accounts missing from diff")
	}
	if td.Unchanged() {
		t.Fatal("accounts reported unchanged")
	}
	if len(td.Inserted) != 1 || td.Inserted[0].Key != "acc_4" || td.Inserted[0].Kind != Inserted {
		t.Errorf("inserted = %+v", td.Inserted)
	}
	if len(td.Deleted) != 1 || td.Deleted[0].Key != "acc_3" || td.Deleted[0].Kind != Deleted {
		t.Errorf("deleted = %+v", td.Deleted)
	}
	if len(td.Updated) != 1 || td.Updated[0].Key != "acc_1" {
		t.Fatalf("updated = %+v", td.Updated)
	}
	cols := td.Updated[0].Columns
	if len(cols) != 1 || cols[0].Column != "balance" {
		t.Fatalf("columns = %+v", cols)
	}
	if delta, ok := cols[0].IntDelta(); !ok || delta != 500 {
		t.Errorf("IntDelta = %d, %v; want 500, true", delta, ok)
	}
}

func TestCompareUnchanged(t *testing.T) {
	s := snap(accounts(map[string]Row{"acc_1": {"id": "acc_1", "balance": json.Number("1")}}))
	d, err := Compare(s, s)
	if err != nil {
		t.Fatal(err)
	}
	td, _ := d.Table("accounts")
	if !td.Unchanged() {
		t.Fatalf("identical snapshots differ: %+v", td)
	}
}

func TestCompareColumnAddedOrRemovedIsAChange(t *testing.T) {
	before := snap(accounts(map[string]Row{"a": {"id": "a", "note": nil}}))
	after := snap(accounts(map[string]Row{"a": {"id": "a"}}))
	d, err := Compare(before, after)
	if err != nil {
		t.Fatal(err)
	}
	td, _ := d.Table("accounts")
	if len(td.Updated) != 1 || td.Updated[0].Columns[0].Column != "note" {
		t.Fatalf("a vanished column must be reported: %+v", td)
	}
}

// Fail closed: snapshots that can't be compared are an error, never "no change".
func TestCompareMismatchedSnapshotsFail(t *testing.T) {
	a := snap(accounts(map[string]Row{}))
	cases := map[string]Snapshot{
		"missing table": snap(),
		"different key": snap(TableSnapshot{Table: "accounts", PrimaryKey: []string{"customer_id"}, Rows: map[string]Row{}}),
		"extra table":   snap(accounts(map[string]Row{}), TableSnapshot{Table: "refunds", PrimaryKey: []string{"id"}}),
	}
	for name, b := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Compare(a, b); !errors.Is(err, ErrIncomparable) {
				t.Fatalf("err = %v, want ErrIncomparable", err)
			}
		})
	}
}

func TestIntDeltaNonNumeric(t *testing.T) {
	cases := []ColumnChange{
		{Column: "x", Before: "a", After: "b"},
		{Column: "x", Before: nil, After: json.Number("1")},
		{Column: "x", Before: json.Number("1.5"), After: json.Number("2")},
	}
	for _, c := range cases {
		if _, ok := c.IntDelta(); ok {
			t.Errorf("IntDelta(%v -> %v) ok, want not ok", c.Before, c.After)
		}
	}
}

func TestRowKey(t *testing.T) {
	r := Row{"a": "x", "b": json.Number("7")}
	if k, err := rowKey(r, []string{"a"}); err != nil || k != "x" {
		t.Errorf("single key = %q, %v", k, err)
	}
	if k, err := rowKey(r, []string{"a", "b"}); err != nil || k != `["x",7]` {
		t.Errorf("composite key = %q, %v", k, err)
	}
	if _, err := rowKey(Row{"a": nil}, []string{"a"}); err == nil {
		t.Error("NULL primary key accepted")
	}
}

func TestValidTableName(t *testing.T) {
	for _, ok := range []string{"accounts", "ledger_entries", "t1"} {
		if !validTable(ok) {
			t.Errorf("%q rejected", ok)
		}
	}
	for _, bad := range []string{"", "Accounts", "a;drop", `a"b`, "public.accounts", "1abc"} {
		if validTable(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
}
