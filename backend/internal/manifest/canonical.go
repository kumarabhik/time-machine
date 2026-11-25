// Package manifest builds immutable, hashed Replay Manifests (design doc §2.1, §9, §33.11).
package manifest

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
)

// Canonical returns a deterministic JSON encoding of v: object keys sorted, no insignificant
// whitespace, and numbers in one canonical form (integral values as plain integers, e.g. 1000.0 and
// 1e3 both become 1000; other values use the shortest exact decimal). Equal content always yields
// equal bytes, so the hash identifies the manifest's content, not its formatting.
func Canonical(v any) ([]byte, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("canonical: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var generic any
	if err := dec.Decode(&generic); err != nil {
		return nil, fmt.Errorf("canonical: %w", err)
	}
	normalized, err := canonicalNumbers(generic)
	if err != nil {
		return nil, err
	}
	out, err := json.Marshal(normalized)
	if err != nil {
		return nil, fmt.Errorf("canonical: %w", err)
	}
	return out, nil
}

func canonicalNumbers(v any) (any, error) {
	switch t := v.(type) {
	case map[string]any:
		for k, child := range t {
			c, err := canonicalNumbers(child)
			if err != nil {
				return nil, err
			}
			t[k] = c
		}
		return t, nil
	case []any:
		for i, child := range t {
			c, err := canonicalNumbers(child)
			if err != nil {
				return nil, err
			}
			t[i] = c
		}
		return t, nil
	case json.Number:
		f, ok := new(big.Float).SetPrec(512).SetString(t.String())
		if !ok {
			return nil, fmt.Errorf("canonical: bad number %q", t)
		}
		if f.IsInt() {
			i, _ := f.Int(nil)
			return json.Number(i.String()), nil
		}
		return json.Number(f.Text('g', -1)), nil
	default:
		return v, nil
	}
}

// Hash returns "sha256:<hex>" of the canonical encoding of v.
func Hash(v any) (string, error) {
	b, err := Canonical(v)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}
