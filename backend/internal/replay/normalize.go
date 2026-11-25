package replay

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// DefaultIgnore lists volatile response fields removed before comparing bodies (§32.2).
var DefaultIgnore = []string{"id", "created_at", "request_id", "trace_id"}

// Normalize parses a JSON body, removes every field whose name is in ignore (at any depth) and
// returns canonical JSON (sorted keys, no insignificant whitespace, numbers kept verbatim).
// Non-JSON bodies are returned as-is, so they still compare byte for byte.
func Normalize(body []byte, ignore []string) ([]byte, error) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || !json.Valid(trimmed) {
		return body, nil
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber() // keep 1000 and 1000.0 distinct, and big integers exact
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("normalize: %w", err)
	}
	drop := make(map[string]bool, len(ignore))
	for _, k := range ignore {
		drop[k] = true
	}
	out, err := json.Marshal(strip(v, drop))
	if err != nil {
		return nil, fmt.Errorf("normalize: %w", err)
	}
	return out, nil
}

func strip(v any, drop map[string]bool) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, child := range t {
			if !drop[k] {
				out[k] = strip(child, drop)
			}
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, child := range t {
			out[i] = strip(child, drop)
		}
		return out
	default:
		return v
	}
}

// EqualBodies reports whether two response bodies are equal after normalization.
func EqualBodies(a, b []byte, ignore []string) (bool, error) {
	na, err := Normalize(a, ignore)
	if err != nil {
		return false, err
	}
	nb, err := Normalize(b, ignore)
	if err != nil {
		return false, err
	}
	return bytes.Equal(na, nb), nil
}
