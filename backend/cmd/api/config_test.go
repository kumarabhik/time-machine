package main

import (
	"errors"
	"testing"
)

func envFrom(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestRedactionKey(t *testing.T) {
	cases := []struct {
		name    string
		vars    map[string]string
		wantErr bool
		wantKey string
	}{
		{"dev without key uses dev default", map[string]string{"TM_ENV": "dev"}, false, devRedactionKey},
		{"dev with key uses it", map[string]string{"TM_ENV": "dev", "TM_REDACTION_KEY": "k"}, false, "k"},
		{"non-dev without key refuses to start", map[string]string{}, true, ""},
		{"non-dev with short key refuses", map[string]string{"TM_REDACTION_KEY": "short"}, true, ""},
		{"non-dev with the dev default refuses", map[string]string{"TM_REDACTION_KEY": devRedactionKey}, true, ""},
		{"non-dev with a real key", map[string]string{"TM_REDACTION_KEY": "a-long-random-key-123456"}, false, "a-long-random-key-123456"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			key, err := redactionKey(envFrom(tc.vars))
			if tc.wantErr {
				if !errors.Is(err, ErrRedactionKey) {
					t.Fatalf("err = %v, want ErrRedactionKey", err)
				}
				return
			}
			if err != nil || string(key) != tc.wantKey {
				t.Fatalf("key = %q, err = %v; want %q", key, err, tc.wantKey)
			}
		})
	}
}
