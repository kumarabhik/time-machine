package jsonin

import (
	"errors"
	"testing"
)

func TestParse_MalformedAndNonObject(t *testing.T) {
	if _, err := Parse([]byte(`{"a":`)); !errors.Is(err, ErrMalformed) {
		t.Errorf("malformed err = %v", err)
	}
	if _, err := Parse([]byte(``)); !errors.Is(err, ErrMalformed) {
		t.Errorf("empty body err = %v", err)
	}
	for _, body := range []string{`[1]`, `"x"`, `null`, `42`} {
		obj, err := Parse([]byte(body))
		if err != nil || len(obj) != 0 {
			t.Errorf("Parse(%s) = %v, %v; want empty object", body, obj, err)
		}
	}
}

// Int must agree with JSON Schema "type: integer" plus minimum/maximum.
func TestInt_MatchesJSONSchemaIntegerSemantics(t *testing.T) {
	cases := []struct {
		raw  string
		want int64
		ok   bool
	}{
		{`5`, 5, true},
		{`5.0`, 5, true},
		{`5e0`, 5, true},
		{`2e1`, 20, true},
		{`1e2`, 0, false}, // 100 is an integer but above max 24
		{` 7 `, 7, true},
		{`5.5`, 0, false},
		{`"5"`, 0, false},
		{`null`, 0, false},
		{`true`, 0, false},
		{`[5]`, 0, false},
		{`0`, 0, false},  // below min 1
		{`25`, 0, false}, // above max 24
		{`-1`, 0, false},
		{`1e400`, 0, false},
		{`9223372036854775808`, 0, false},
	}
	for _, c := range cases {
		obj, err := Parse([]byte(`{"n":` + c.raw + `}`))
		if err != nil {
			t.Fatalf("parse %s: %v", c.raw, err)
		}
		got, ok := obj.Int("n", 1, 24)
		if ok != c.ok || got != c.want {
			t.Errorf("Int(%s) = %d, %v; want %d, %v", c.raw, got, ok, c.want, c.ok)
		}
	}
	obj, _ := Parse([]byte(`{}`))
	if _, ok := obj.Int("n", 1, 24); ok {
		t.Error("missing field accepted")
	}
}

func TestString(t *testing.T) {
	obj, _ := Parse([]byte(`{"s":"x","n":1,"z":null}`))
	if s, ok := obj.String("s"); !ok || s != "x" {
		t.Errorf("String(s) = %q, %v", s, ok)
	}
	for _, f := range []string{"n", "z", "missing"} {
		if _, ok := obj.String(f); ok {
			t.Errorf("String(%s) accepted a non-string", f)
		}
	}
	if !obj.Present("z") || obj.Present("missing") {
		t.Error("Present is wrong")
	}
}
