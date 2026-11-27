package storage

import (
	"encoding/json"
	"testing"
)

// Numbers must be hashed by their exact text (design §35.6, DEC-042). A float64 round trip
// collapses integers above 2^53, which would give two different replay requests one key.
func TestCanonicalDigestKeepsExactNumbers(t *testing.T) {
	tests := []struct {
		name string
		a, b any
	}{
		{
			name: "integers above 2^53 from raw JSON",
			a:    json.RawMessage(`{"amount":9007199254740993}`),
			b:    json.RawMessage(`{"amount":9007199254740992}`),
		},
		{
			name: "int64 values above 2^53",
			a:    map[string]any{"amount": int64(9007199254740993)},
			b:    map[string]any{"amount": int64(9007199254740992)},
		},
		{
			name: "max int64 and its float neighbour",
			a:    map[string]any{"amount": int64(9223372036854775807)},
			b:    map[string]any{"amount": int64(9223372036854775806)},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			da, err := CanonicalDigest(tc.a)
			if err != nil {
				t.Fatalf("digest a: %v", err)
			}
			db, err := CanonicalDigest(tc.b)
			if err != nil {
				t.Fatalf("digest b: %v", err)
			}
			if da == db {
				t.Fatalf("different numbers gave the same digest %s", da)
			}
		})
	}
}

// The canonical form must still be independent of key order and of struct vs map encoding.
func TestCanonicalDigestStillCanonical(t *testing.T) {
	type pair struct {
		B int64  `json:"b"`
		A string `json:"a"`
	}
	fromStruct, err := CanonicalDigest(pair{B: 9007199254740993, A: "x"})
	if err != nil {
		t.Fatal(err)
	}
	fromRaw, err := CanonicalDigest(json.RawMessage(`{"b":9007199254740993,"a":"x"}`))
	if err != nil {
		t.Fatal(err)
	}
	fromMap, err := CanonicalDigest(map[string]any{"a": "x", "b": json.Number("9007199254740993")})
	if err != nil {
		t.Fatal(err)
	}
	if fromStruct != fromRaw || fromRaw != fromMap {
		t.Fatalf("equal data gave different digests: struct %s raw %s map %s", fromStruct, fromRaw, fromMap)
	}
}
