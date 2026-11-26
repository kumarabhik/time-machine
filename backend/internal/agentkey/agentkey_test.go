package agentkey

import (
	"errors"
	"regexp"
	"testing"
)

func set() []Evidence {
	return []Evidence{
		{Kind: "error", Content: "runtime.Error: integer divide by zero at payment/installment.go:12"},
		{Kind: "request", Content: `POST /api/payments {"amount":1000,"installments":0}`},
		{Kind: "commit_diff", Content: "- if installments < 1 {"},
	}
}

func TestLabelIsOrderIndependent(t *testing.T) {
	a, err := Label(set())
	if err != nil {
		t.Fatal(err)
	}
	rev := set()
	rev[0], rev[2] = rev[2], rev[0]
	b, err := Label(rev)
	if err != nil {
		t.Fatal(err)
	}
	for i := range a {
		if a[i].ID != b[i].ID || a[i].Content != b[i].Content {
			t.Fatalf("labels depend on collection order: %+v vs %+v", a[i], b[i])
		}
	}
	if a[0].ID != "E001" || a[0].Kind != "commit_diff" {
		t.Fatalf("first = %+v", a[0])
	}
	ha, _ := SetHash(a)
	hb, _ := SetHash(b)
	if ha != hb || !regexp.MustCompile(`^sha256:[0-9a-f]{64}$`).MatchString(ha) {
		t.Fatalf("set hashes %s %s", ha, hb)
	}
}

func TestSetHashChangesWithContent(t *testing.T) {
	a, _ := Label(set())
	changed := set()
	changed[1].Content += " "
	b, _ := Label(changed)
	ha, _ := SetHash(a)
	hb, _ := SetHash(b)
	if ha == hb {
		t.Fatal("one byte of evidence changed and the hash did not")
	}
}

func TestLabelRejects(t *testing.T) {
	cases := map[string][]Evidence{
		"empty":        nil,
		"unknown kind": {{Kind: "rumour", Content: "x"}},
		"duplicate":    {{Kind: "log", Content: "x"}, {Kind: "log", Content: "x"}},
	}
	for name, items := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Label(items); !errors.Is(err, ErrEvidence) {
				t.Fatalf("err = %v", err)
			}
		})
	}
	// The same content under two kinds is two items.
	if _, err := Label([]Evidence{{Kind: "log", Content: "x"}, {Kind: "error", Content: "x"}}); err != nil {
		t.Fatal(err)
	}
}

// F-7: two installs with different investigation and run IDs produce the same key once the
// install-specific values are normalized.
func TestNormalizeMakesInstallsAgree(t *testing.T) {
	install := func(inv, run string) string {
		content := "replay of " + inv + " in run_" + run + "_g1: HTTP_500_RECOVERED"
		items := []Evidence{{Kind: "replay_observation", Content: Normalize(content, map[string]string{inv: "<investigation>", "run_" + run + "_g1": "<clone>"})}}
		l, err := Label(items)
		if err != nil {
			t.Fatal(err)
		}
		h, _ := SetHash(l)
		fh, err := FieldsHash(map[string]any{"incident_summary": "500 on POST /api/payments"})
		if err != nil {
			t.Fatal(err)
		}
		k, err := ReplayKey(KeyInput{Role: "detective", PromptVersion: "detective/v1", Model: Model{Name: "m", MaxOutputTokens: 2000},
			EvidenceSetHash: h, PolicyVersion: "v3.1", FieldsHash: fh})
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	if a, b := install("inv_1a2b", "g2_aaaa"), install("inv_9f9f", "g2_bbbb"); a != b {
		t.Fatalf("fresh installs disagree: %s vs %s", a, b)
	}
	// Longest value first: a volatile value inside another doesn't corrupt it.
	if got := Normalize("inv_1-x inv_1", map[string]string{"inv_1": "<i>", "inv_1-x": "<ix>"}); got != "<ix> <i>" {
		t.Fatalf("Normalize = %q", got)
	}
}

// RQ-10: the fields hash is canonical (key order and JSON spelling don't matter) and changes
// when any value changes, including nested ones.
func TestFieldsHashIsCanonical(t *testing.T) {
	a, err := FieldsHash(map[string]any{"feedback": []any{"case P3 failed"}, "hypotheses": []any{map[string]any{"id": "H1", "evidence": []any{"E001"}}}})
	if err != nil {
		t.Fatal(err)
	}
	b, err := FieldsHash(map[string]any{"hypotheses": []any{map[string]any{"evidence": []any{"E001"}, "id": "H1"}}, "feedback": []any{"case P3 failed"}})
	if err != nil {
		t.Fatal(err)
	}
	if a != b || !regexp.MustCompile(`^sha256:[0-9a-f]{64}$`).MatchString(a) {
		t.Fatalf("hashes %s %s", a, b)
	}
	c, _ := FieldsHash(map[string]any{"feedback": []any{"case P4 failed"}, "hypotheses": []any{map[string]any{"id": "H1", "evidence": []any{"E001"}}}})
	if c == a {
		t.Fatal("a changed feedback line did not change the fields hash")
	}
	empty, err := FieldsHash(nil)
	if err != nil || empty == a {
		t.Fatalf("empty fields: %s %v", empty, err)
	}
}

func TestReplayKeyCoversEveryField(t *testing.T) {
	base := KeyInput{Role: "defense", PromptVersion: "p1", Model: Model{Name: "m", Temperature: 0, MaxOutputTokens: 100},
		EvidenceSetHash: "sha256:aa", CandidateHash: "sha256:c", PolicyVersion: "v3.1", FieldsHash: "sha256:f1"}
	k0, err := ReplayKey(base)
	if err != nil {
		t.Fatal(err)
	}
	muts := map[string]func(*KeyInput){
		"role":        func(k *KeyInput) { k.Role = "prosecutor" },
		"prompt":      func(k *KeyInput) { k.PromptVersion = "p2" },
		"model":       func(k *KeyInput) { k.Model.Name = "m2" },
		"temperature": func(k *KeyInput) { k.Model.Temperature = 0.1 },
		"evidence":    func(k *KeyInput) { k.EvidenceSetHash = "sha256:bb" },
		"candidate":   func(k *KeyInput) { k.CandidateHash = "sha256:d" },
		"policy":      func(k *KeyInput) { k.PolicyVersion = "v4" },
		// RQ-10: the role's request fields (hypotheses, files, feedback, contract, diff...).
		"fields": func(k *KeyInput) { k.FieldsHash = "sha256:f2" },
	}
	for name, mut := range muts {
		k := base
		mut(&k)
		got, err := ReplayKey(k)
		if err != nil || got == k0 {
			t.Errorf("%s: key unchanged (%v)", name, err)
		}
	}
	for name, mut := range map[string]func(*KeyInput){
		"bad role":    func(k *KeyInput) { k.Role = "judge" },
		"no prompt":   func(k *KeyInput) { k.PromptVersion = "" },
		"no model":    func(k *KeyInput) { k.Model.Name = "" },
		"no evidence": func(k *KeyInput) { k.EvidenceSetHash = "" },
		"no policy":   func(k *KeyInput) { k.PolicyVersion = "" },
		"no fields":   func(k *KeyInput) { k.FieldsHash = "" },
	} {
		k := base
		mut(&k)
		if _, err := ReplayKey(k); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}
