// Package jsonin parses request bodies field by field with JSON Schema semantics, so the app
// and the Judge's schema-based rule classifier always agree on what is valid (contracts/business).
// Not on the Defense allowlist.
package jsonin

import (
	"bytes"
	"encoding/json"
	"errors"
	"math/big"
)

// ErrMalformed means the body is not valid JSON.
var ErrMalformed = errors.New("malformed JSON")

// Object is a parsed JSON body. A body that is valid JSON but not an object is an empty Object,
// so every required field reports as missing.
type Object map[string]json.RawMessage

// Parse validates the body as JSON and returns its top-level fields.
func Parse(body []byte) (Object, error) {
	if !json.Valid(body) {
		return nil, ErrMalformed
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(body, &obj); err != nil {
		return Object{}, nil //nolint:nilerr // valid JSON that is not an object: all fields missing
	}
	if obj == nil {
		return Object{}, nil
	}
	return Object(obj), nil
}

// Present reports whether the field exists (even if null).
func (o Object) Present(name string) bool {
	_, ok := o[name]
	return ok
}

// Int returns the field as an int64 if it is a JSON number with an integral value in [min, max].
// Like JSON Schema "type: integer", 1000 and 1000.0 are integers; 1.5, "0", null and missing are not.
func (o Object) Int(name string, min, max int64) (int64, bool) {
	raw, ok := o[name]
	if !ok {
		return 0, false
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || !(raw[0] == '-' || (raw[0] >= '0' && raw[0] <= '9')) {
		return 0, false // string, null, bool, object, array
	}
	f, _, err := big.ParseFloat(string(raw), 10, 256, big.ToNearestEven)
	if err != nil || !f.IsInt() {
		return 0, false
	}
	i, acc := f.Int64()
	if acc != big.Exact || i < min || i > max {
		return 0, false
	}
	return i, true
}

// String returns the field if it is a JSON string.
func (o Object) String(name string) (string, bool) {
	raw, ok := o[name]
	if !ok {
		return "", false
	}
	// json.Unmarshal accepts null into a string without error; JSON Schema "type: string" does not.
	if raw = bytes.TrimSpace(raw); len(raw) == 0 || raw[0] != '"' {
		return "", false
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", false
	}
	return s, true
}
