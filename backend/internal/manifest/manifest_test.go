package manifest

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func exampleManifest(t *testing.T) (Manifest, []byte) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(repoRoot(t), "contracts", "examples", "manifest.zero-installments.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m, raw
}

func validator(t *testing.T) *Validator {
	t.Helper()
	v, err := NewValidator(repoRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// ---------- canonical encoding (M01, §22.4 "identical canonical content yields identical hash") ----------

func TestCanonical_IgnoresKeyOrderWhitespaceAndNumberSpelling(t *testing.T) {
	var a, b any
	_ = json.Unmarshal([]byte(`{"b": 1000, "a": {"y": [1, 2.50], "x": "s"}}`), &a)
	_ = json.Unmarshal([]byte(`{"a":{"x":"s","y":[1.0,2.5]},"b":1e3}`), &b)
	ca, err := Canonical(a)
	if err != nil {
		t.Fatal(err)
	}
	cb, _ := Canonical(b)
	if string(ca) != string(cb) {
		t.Fatalf("canonical forms differ:\n%s\n%s", ca, cb)
	}
	if string(ca) != `{"a":{"x":"s","y":[1,2.5]},"b":1000}` {
		t.Fatalf("unexpected canonical form %s", ca)
	}
	ha, _ := Hash(a)
	hb, _ := Hash(b)
	if ha != hb || !strings.HasPrefix(ha, "sha256:") {
		t.Fatalf("hashes %s / %s", ha, hb)
	}
}

func TestCanonical_DifferentContentDifferentHash(t *testing.T) {
	h1, _ := Hash(map[string]any{"installments": 0})
	h2, _ := Hash(map[string]any{"installments": 1})
	h3, _ := Hash(map[string]any{"installments": "0"})
	if h1 == h2 || h1 == h3 {
		t.Fatal("different content hashed equal")
	}
}

func TestCanonical_BigIntegersStayExact(t *testing.T) {
	var v any
	d := json.NewDecoder(strings.NewReader(`{"n": 9007199254740993}`))
	d.UseNumber()
	_ = d.Decode(&v)
	c, _ := Canonical(v)
	if string(c) != `{"n":9007199254740993}` {
		t.Fatalf("got %s", c)
	}
}

// The Go struct must carry every field of the contract example: no silent drift (DEC-007).
func TestManifestStruct_RoundTripsTheContractExample(t *testing.T) {
	m, raw := exampleManifest(t)
	var generic any
	_ = json.Unmarshal(raw, &generic)
	want, _ := Canonical(generic)
	got, err := Canonical(m)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Fatalf("struct round trip lost or changed fields:\nstruct: %s\nraw:    %s", got, want)
	}
}

// ---------- fidelity (M02) and feasibility (M03) ----------

func captured(required bool) InputRecord {
	return InputRecord{Status: StatusCaptured, Required: required}
}

func baseInputs() map[string]InputRecord {
	return map[string]InputRecord{
		"commit":               captured(true),
		"request":              captured(true),
		"request_body":         captured(true),
		"db_pre_state":         captured(true),
		"dependency_responses": captured(false),
		"clock":                captured(false),
		"rng_seed":             captured(false),
		"auth_context":         {Status: StatusCaptured},
	}
}

func TestAssess_Rules(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(map[string]InputRecord)
		want   string
	}{
		{"everything captured", func(map[string]InputRecord) {}, FidelityHigh},
		{"redacted but behavior preserved", func(m map[string]InputRecord) {
			m["request_body"] = InputRecord{Status: StatusRedacted, Required: true, BehaviorPreserved: true}
		}, FidelityHigh},
		{"redacted, behavior lost, on code path", func(m map[string]InputRecord) {
			m["request_body"] = InputRecord{Status: StatusRedacted, Required: true}
		}, FidelityApproximate},
		{"synthetic DB fixture (demo case 1)", func(m map[string]InputRecord) {
			m["db_pre_state"] = InputRecord{Status: StatusSynthetic, Required: true}
		}, FidelityApproximate},
		{"inferred auth on code path", func(m map[string]InputRecord) {
			m["auth_context"] = InputRecord{Status: StatusInferred, OnCodePath: true}
		}, FidelityApproximate},
		{"optional missing, off code path", func(m map[string]InputRecord) {
			m["auth_context"] = InputRecord{Status: StatusMissing}
		}, FidelityHigh},
		{"optional missing, on code path", func(m map[string]InputRecord) {
			m["auth_context"] = InputRecord{Status: StatusMissing, OnCodePath: true}
		}, FidelityApproximate},
		{"required request body missing (demo: missing context)", func(m map[string]InputRecord) {
			m["request_body"] = InputRecord{Status: StatusMissing, Required: true}
		}, FidelityForensic},
		{"forensic beats approximate", func(m map[string]InputRecord) {
			m["db_pre_state"] = InputRecord{Status: StatusSynthetic, Required: true}
			m["commit"] = InputRecord{Status: StatusMissing, Required: true}
		}, FidelityForensic},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := baseInputs()
			tc.mutate(in)
			if got, _ := Assess(in); got != tc.want {
				t.Fatalf("fidelity %s, want %s", got, tc.want)
			}
		})
	}
}

func TestAnalyze_MessagesAndReplayability(t *testing.T) {
	approx := baseInputs()
	approx["db_pre_state"] = InputRecord{Status: StatusSynthetic, Required: true}
	approx["auth_context"] = InputRecord{Status: StatusMissing, OnCodePath: true}
	f := Analyze(approx)
	if !f.CanReplay || !f.RequiresConfirmation {
		t.Fatalf("APPROXIMATE must be replayable only with confirmation: %+v", f)
	}
	if f.Message != "APPROXIMATE: auth_context is MISSING, db_pre_state is SYNTHETIC; provide them or proceed explicitly" {
		t.Fatalf("message %q", f.Message)
	}

	forensic := baseInputs()
	forensic["request_body"] = InputRecord{Status: StatusMissing, Required: true}
	f = Analyze(forensic)
	if f.CanReplay || f.Fidelity != FidelityForensic || !strings.Contains(f.Message, "request_body is MISSING") {
		t.Fatalf("FORENSIC must not replay: %+v", f)
	}

	high := Analyze(baseInputs())
	if !high.CanReplay || high.RequiresConfirmation || len(high.Reasons) != 0 {
		t.Fatalf("HIGH: %+v", high)
	}
}

// ---------- Seal ----------

func TestSeal_ValidExampleGetsFidelityAssumptionsAndStableHash(t *testing.T) {
	m, _ := exampleManifest(t)
	in := baseInputs()
	in["db_pre_state"] = InputRecord{Status: StatusSynthetic, Required: true}
	s1, err := Seal(m, in, validator(t))
	if err != nil {
		t.Fatal(err)
	}
	if s1.Manifest.Fidelity != FidelityApproximate || !s1.Feasibility.RequiresConfirmation {
		t.Fatalf("fidelity %s", s1.Manifest.Fidelity)
	}
	found := false
	for _, a := range s1.Manifest.Assumptions {
		if a == "db_pre_state is synthetic, not captured from production" {
			found = true
		}
	}
	if !found {
		t.Fatalf("assumptions %v", s1.Manifest.Assumptions)
	}
	s2, _ := Seal(m, in, validator(t))
	if s1.ContentHash != s2.ContentHash {
		t.Fatal("sealing the same inputs twice gave different hashes")
	}
	in["clock"] = InputRecord{Status: StatusInferred}
	s3, _ := Seal(m, in, validator(t))
	if s3.ContentHash == s1.ContentHash {
		t.Fatal("a changed input status must change the hash")
	}
}

func TestSeal_RejectsSchemaViolations(t *testing.T) {
	v := validator(t)
	bad := map[string]func(*Manifest){
		"short commit":         func(m *Manifest) { m.Source.CommitSHA = "4f4f358" },
		"network not isolated": func(m *Manifest) { m.ExecutionPolicy.Network = "bridge" },
		"two repeats":          func(m *Manifest) { m.ExecutionPolicy.RepeatsPerCase = 2 },
		"production secrets":   func(m *Manifest) { m.Configuration.SecretsProfile = "production" },
		"no editable paths":    func(m *Manifest) { m.Source.EditablePaths = nil },
		"no scenario steps":    func(m *Manifest) { m.Scenario.Steps = nil },
	}
	for name, mutate := range bad {
		t.Run(name, func(t *testing.T) {
			m, _ := exampleManifest(t)
			mutate(&m)
			if _, err := Seal(m, baseInputs(), v); !errors.Is(err, ErrInvalid) {
				t.Fatalf("err = %v, want ErrInvalid", err)
			}
		})
	}
}

// "No flags" has exactly one spelling, so nil and empty maps hash the same.
func TestSeal_EmptyCollectionsAreCanonical(t *testing.T) {
	m, _ := exampleManifest(t)
	m.Configuration.FeatureFlags = nil
	m.Configuration.Env = nil
	a, err := Seal(m, baseInputs(), validator(t))
	if err != nil {
		t.Fatal(err)
	}
	m.Configuration.FeatureFlags = map[string]any{}
	m.Configuration.Env = map[string]string{}
	b, _ := Seal(m, baseInputs(), validator(t))
	if a.ContentHash != b.ContentHash {
		t.Fatal("nil and empty maps hashed differently")
	}
}

func TestSeal_NewVersionNeedsParent(t *testing.T) {
	m, _ := exampleManifest(t)
	m.ManifestVersion = 2
	if _, err := Seal(m, baseInputs(), validator(t)); !errors.Is(err, ErrVersionChain) {
		t.Fatalf("err = %v, want ErrVersionChain", err)
	}
	m.ParentManifestHash = "sha256:" + strings.Repeat("a", 64)
	if _, err := Seal(m, baseInputs(), validator(t)); err != nil {
		t.Fatalf("version 2 with parent: %v", err)
	}
}

func TestMergeAssumptions_DuplicatesInExistingAreSafe(t *testing.T) {
	got := mergeAssumptions([]string{"x", "x", "a"}, []Reason{{Input: "clock", Status: StatusInferred}})
	if len(got) != 3 || got[0] != "x" || got[1] != "a" {
		t.Fatalf("got %v", got)
	}
}
