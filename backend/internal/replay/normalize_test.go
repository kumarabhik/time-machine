package replay

import (
	"math/rand/v2"
	"strconv"
	"testing"
)

func TestNormalize_RemovesVolatileFieldsAtAnyDepthAndSortsKeys(t *testing.T) {
	got, err := Normalize([]byte(`{
		"payment_id": "pay_1", "id": "x1", "created_at": "2026-11-24T11:32:04Z",
		"amount": 1000, "meta": {"request_id": "r9", "trace_id": "t", "note": "ok"},
		"items": [{"id": 1, "v": 2}, {"id": 3, "v": 4}]
	}`), DefaultIgnore)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"amount":1000,"items":[{"v":2},{"v":4}],"meta":{"note":"ok"},"payment_id":"pay_1"}`
	if string(got) != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

// Property (§32.10): normalization makes runs with different volatile IDs equal, and only those.
func TestNormalize_RunsWithDifferentIDsAreEqual(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for i := range 2000 {
		amount := strconv.Itoa(rng.IntN(1_000_000))
		a := `{"id":"pay_` + strconv.Itoa(rng.Int()) + `","request_id":"` + strconv.Itoa(i) + `","amount":` + amount + `,"status":"CAPTURED"}`
		b := `{"status":"CAPTURED","amount":` + amount + `,"request_id":"other","id":"pay_` + strconv.Itoa(rng.Int()) + `"}`
		eq, err := EqualBodies([]byte(a), []byte(b), DefaultIgnore)
		if err != nil || !eq {
			t.Fatalf("iteration %d: %s vs %s should be equal (err %v)", i, a, b, err)
		}
		c := `{"status":"CAPTURED","amount":` + amount + `1,"id":"x"}`
		if eq, _ := EqualBodies([]byte(a), []byte(c), DefaultIgnore); eq {
			t.Fatalf("iteration %d: a different amount compared equal", i)
		}
	}
}

func TestNormalize_NumbersAreKeptVerbatim(t *testing.T) {
	eq, _ := EqualBodies([]byte(`{"n":1000}`), []byte(`{"n":1000.0}`), nil)
	if eq {
		t.Error("1000 and 1000.0 must not be silently merged in a byte-level comparison")
	}
	big, _ := Normalize([]byte(`{"n":9007199254740993}`), nil)
	if string(big) != `{"n":9007199254740993}` {
		t.Errorf("big integer lost precision: %s", big)
	}
}

func TestNormalize_NonJSONIsComparedVerbatim(t *testing.T) {
	for _, body := range []string{"", "internal error", `{"broken":`} {
		got, err := Normalize([]byte(body), DefaultIgnore)
		if err != nil || string(got) != body {
			t.Errorf("Normalize(%q) = %q, %v", body, got, err)
		}
	}
	eq, _ := EqualBodies([]byte("a"), []byte("b"), nil)
	if eq {
		t.Error("different non-JSON bodies compared equal")
	}
}
