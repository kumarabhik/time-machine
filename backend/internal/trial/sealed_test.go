package trial

// Spec task 4.5: the human suites (protected tests and sealed holdouts) are loaded only if the
// file hashes to the manifest's pin, and a loaded holdout cannot leak through a print, a log
// line or a JSON encoding (R3.15, R5.10, R8.5, DEC-033).

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"timemachine/backend/internal/judge"
	"timemachine/backend/internal/storage"
)

func memRead(files map[string][]byte) func(string) ([]byte, error) {
	return func(path string) ([]byte, error) {
		b, ok := files[path]
		if !ok {
			return nil, os.ErrNotExist
		}
		return b, nil
	}
}

func suiteJSON(visibility, route string, version int, cases ...obj) []byte {
	return js(obj{"suite": "s", "route": route, "visibility": visibility, "contract_version": version, "cases": cases})
}

func humanCase(id, rule string, body any, expect obj) obj {
	return obj{"case_id": id, "intent": "human " + id, "contract_rule": rule,
		"steps": []any{obj{"request": obj{"method": "POST", "path": "/api/payments", "body": body}}}, "expect": expect}
}

func TestLoadSuite_TheDemoSuitesLoadAgainstTheirContracts(t *testing.T) {
	v := newValidator(t)
	for _, tc := range []struct{ route, contract, protected, holdout string }{
		{"POST /api/payments", "payments-create.yaml", "payments-create.json", "payments-create.json"},
		{"POST /api/payments/{id}/refund", "payments-refund.yaml", "payments-refund.json", "payments-refund.json"},
	} {
		c := contractOf(t, tc.contract)
		if c.Route != tc.route {
			t.Fatalf("contract route = %q", c.Route)
		}
		for _, s := range []struct{ kind, dir, file string }{
			{Protected, "protected-tests", tc.protected},
			{Holdout, "holdouts", tc.holdout},
		} {
			t.Run(s.kind+" "+tc.contract, func(t *testing.T) {
				data := repoFile(t, "demo", s.dir, s.file)
				read := memRead(map[string][]byte{"suite.json": data})
				sealed, err := v.LoadSuite(read, "suite.json", storage.Digest(data), s.kind, c)
				if err != nil {
					t.Fatalf("LoadSuite: %v", err)
				}
				if sealed.Len() < 3 {
					t.Errorf("only %d cases", sealed.Len())
				}
				wantSuite := judge.SuiteProtected
				prefixes := []string{"PT", "PR"}
				if s.kind == Holdout {
					wantSuite, prefixes = judge.SuiteHoldout, []string{"H", "HR"}
				}
				for _, cs := range sealed.Cases() {
					if cs.Suite != wantSuite {
						t.Errorf("case %s has suite %q, want %q", cs.CaseID, cs.Suite, wantSuite)
					}
					if !strings.HasPrefix(cs.CaseID, prefixes[0]) && !strings.HasPrefix(cs.CaseID, prefixes[1]) {
						t.Errorf("case id %s is not in the %s id space", cs.CaseID, s.kind)
					}
				}
			})
		}
	}
}

func TestLoadSuite_ADigestThatDiffersLoadsNothing(t *testing.T) {
	v := newValidator(t)
	c := contractOf(t, "payments-create.yaml")
	data := repoFile(t, "demo", "protected-tests", "payments-create.json")
	pin := storage.Digest(data)
	t.Run("the file changed after the manifest was sealed", func(t *testing.T) {
		changed := []byte(strings.Replace(string(data), "PT1", "PT9", 1))
		s, err := v.LoadSuite(memRead(map[string][]byte{"s": changed}), "s", pin, Protected, c)
		if !errors.Is(err, ErrDigestMismatch) {
			t.Fatalf("error = %v, want ErrDigestMismatch", err)
		}
		if s.Len() != 0 || len(s.Cases()) != 0 {
			t.Error("nothing may be loaded from a file whose digest differs")
		}
	})
	t.Run("a one-byte difference", func(t *testing.T) {
		_, err := v.LoadSuite(memRead(map[string][]byte{"s": append(append([]byte(nil), data...), '\n')}), "s", pin, Protected, c)
		if !errors.Is(err, ErrDigestMismatch) {
			t.Errorf("error = %v", err)
		}
	})
	t.Run("an empty pin means there is nothing to load", func(t *testing.T) {
		if _, err := v.LoadSuite(memRead(map[string][]byte{"s": data}), "s", "", Holdout, c); err == nil {
			t.Error("a suite without a pinned digest must not load")
		}
	})
	t.Run("a pin that is not a sha256 digest", func(t *testing.T) {
		if _, err := v.LoadSuite(memRead(map[string][]byte{"s": data}), "s", "sha256:abc", Protected, c); err == nil {
			t.Error("a malformed pin must not load")
		}
	})
	t.Run("an unreadable file", func(t *testing.T) {
		if _, err := v.LoadSuite(memRead(nil), "missing.json", pin, Protected, c); err == nil {
			t.Error("a missing file must be an error")
		}
	})
	t.Run("the control: the right digest loads", func(t *testing.T) {
		if _, err := v.LoadSuite(memRead(map[string][]byte{"s": data}), "s", pin, Protected, c); err != nil {
			t.Errorf("LoadSuite: %v", err)
		}
	})
}

func TestLoadSuite_TheFileMustFitTheContractAndTheIDSpace(t *testing.T) {
	v := newValidator(t)
	c := contractOf(t, "payments-create.yaml")
	good := humanCase("PT1", "valid_payment", payment("cus_a", 5000, "USD", 3), expectOf([]int{201}, "", rowsCreated, 1, "payment_id"))
	load := func(visibility string, data []byte) error {
		_, err := v.LoadSuite(memRead(map[string][]byte{"s": data}), "s", storage.Digest(data), visibility, c)
		return err
	}
	if err := load(Protected, suiteJSON("protected", c.Route, 1, good)); err != nil {
		t.Fatalf("the control suite must load: %v", err)
	}
	tests := []struct {
		name string
		data []byte
		kind string
	}{
		{"a protected suite asked for as holdout", suiteJSON("protected", c.Route, 1, good), Holdout},
		{"a holdout file asked for as protected", suiteJSON("holdout", c.Route, 1, good), Protected},
		{"another route", suiteJSON("protected", "POST /api/payments/{id}/refund", 1, good), Protected},
		{"another contract version", suiteJSON("protected", c.Route, 2, good), Protected},
		{"a holdout id in a protected suite", suiteJSON("protected", c.Route, 1, humanCase("H1", "valid_payment", payment("cus_a", 5000, "USD", 3), expectOf([]int{201}, "", rowsCreated, 1))), Protected},
		{"a protected id in a holdout suite", suiteJSON("holdout", c.Route, 1, good), Holdout},
		{"a Prosecutor id", suiteJSON("protected", c.Route, 1, humanCase("P1", "valid_payment", payment("cus_a", 5000, "USD", 3), expectOf([]int{201}, "", rowsCreated, 1))), Protected},
		{"a rule the contract does not have", suiteJSON("protected", c.Route, 1, humanCase("PT1", "no_such_rule", payment("cus_a", 5000, "USD", 3), expectOf([]int{201}, "", rowsCreated, 1))), Protected},
		{"a duplicate case id", suiteJSON("protected", c.Route, 1, good, good), Protected},
		{"no cases", suiteJSON("protected", c.Route, 1), Protected},
		{"a case with no expect", suiteJSON("protected", c.Route, 1, obj{"case_id": "PT1", "intent": "x", "contract_rule": "valid_payment", "steps": good["steps"]}), Protected},
		{"not JSON", []byte("{{{"), Protected},
		{"an unknown suite field", js(obj{"suite": "s", "route": c.Route, "visibility": "protected", "contract_version": 1, "cases": []any{good}, "extra": 1}), Protected},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := load(tc.kind, tc.data); err == nil {
				t.Error("want an error")
			}
		})
	}
}

// R8.5: a holdout never reaches an event, a log line or an API response by accident.
func TestSealed_DoesNotPrintLogOrMarshalItsCases(t *testing.T) {
	v := newValidator(t)
	c := contractOf(t, "payments-create.yaml")
	secret := humanCase("H1", "valid_payment", payment("cus_secret", 123457, "USD", 17), expectOf([]int{201}, "", rowsCreated, 1, "payment_id"))
	data := suiteJSON("holdout", c.Route, 1, secret)
	s, err := v.LoadSuite(memRead(map[string][]byte{"s": data}), "s", storage.Digest(data), Holdout, c)
	if err != nil || s.Len() != 1 {
		t.Fatalf("control: LoadSuite = %d cases, %v", s.Len(), err)
	}
	leaks := []string{"cus_secret", "123457", "H1", "human H1", "valid_payment", "installments"}
	for _, format := range []string{"%v", "%+v", "%#v", "%s", "%q", "%d"} {
		out := fmt.Sprintf(format, s)
		for _, leak := range leaks {
			if strings.Contains(out, leak) {
				t.Errorf("Sprintf(%q) leaks %q: %s", format, leak, out)
			}
		}
		out = fmt.Sprintf(format, &s)
		for _, leak := range leaks {
			if strings.Contains(out, leak) {
				t.Errorf("Sprintf(%q) of a pointer leaks %q: %s", format, leak, out)
			}
		}
	}
	if b, err := json.Marshal(s); err == nil {
		t.Errorf("json.Marshal accepted a sealed suite: %s", b)
	}
	if b, err := json.Marshal(obj{"suite": s}); err == nil {
		t.Errorf("a sealed suite inside another value was marshaled: %s", b)
	}
	if b, err := s.MarshalText(); err == nil {
		t.Errorf("MarshalText accepted a sealed suite: %s", b)
	}
	if out := fmt.Sprint(s); !strings.Contains(out, "sealed") {
		t.Errorf("a sealed suite should say it is sealed: %q", out)
	}
	t.Run("Cases returns a copy", func(t *testing.T) {
		cs := s.Cases()
		cs[0].CaseID = "CHANGED"
		if s.Cases()[0].CaseID != "H1" {
			t.Error("changing the returned slice changed the sealed suite")
		}
	})
}

func TestLoadSuite_TheDemoFilesAreOnlyEverRead(t *testing.T) {
	// Guard against a loader that writes: the suite directories must be unchanged by loading.
	dir := filepath.Join("..", "..", "..", "demo", "holdouts")
	before, err := os.ReadFile(filepath.Join(dir, "payments-create.json"))
	if err != nil {
		t.Fatal(err)
	}
	v := newValidator(t)
	c := contractOf(t, "payments-create.yaml")
	if _, err := v.LoadSuite(os.ReadFile, filepath.Join(dir, "payments-create.json"), storage.Digest(before), Holdout, c); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(filepath.Join(dir, "payments-create.json"))
	if string(before) != string(after) {
		t.Error("loading changed the file")
	}
}
