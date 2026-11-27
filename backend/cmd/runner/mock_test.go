package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"timemachine/backend/internal/mockrec"
)

func TestMockHolderFailsClosedThenServesPlan(t *testing.T) {
	h := &mockHolder{}
	mock := httptest.NewServer(h.serveMock())
	defer mock.Close()
	ctl := httptest.NewServer(h.serveControl())
	defer ctl.Close()

	post := func(path, body string) int {
		resp, err := http.Post(mock.URL+path, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}

	// Before any plan: every call is unexpected.
	if st := post("/payment_gateway/v1/charges", `{"amount":1}`); st != mockrec.UnexpectedStatus {
		t.Fatalf("pre-plan status = %d", st)
	}

	plan := `{"dependencies":[{"name":"payment_gateway","operations":{"charge":"POST /v1/charges"},
		"fixtures":[{"operation":"charge","times":1,"required":true,"response":{"status":200,"body":{"ok":true}}}]}]}`
	put := func() int {
		req, _ := http.NewRequest(http.MethodPut, ctl.URL+"/mock/plan", strings.NewReader(plan))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if st := put(); st != http.StatusOK {
		t.Fatalf("load plan = %d", st)
	}
	if st := put(); st != http.StatusConflict {
		t.Fatalf("second plan load = %d, want 409", st)
	}
	if st := post("/payment_gateway/v1/charges", `{"amount":1}`); st != 200 {
		t.Fatalf("planned call = %d", st)
	}

	resp, err := http.Get(ctl.URL + "/mock/recording")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var rec mockrec.Recording
	if err := json.NewDecoder(resp.Body).Decode(&rec); err != nil {
		t.Fatal(err)
	}
	if len(rec.Calls) != 2 || !rec.Calls[0].Unexpected || rec.Calls[1].Unexpected || rec.Calls[1].Seq != 2 {
		t.Fatalf("calls = %+v", rec.Calls)
	}
	if rec.OK() {
		t.Fatal("a pre-plan call must make the recording fail")
	}
	if rec.Counts["payment_gateway.charge"] != 1 {
		t.Errorf("counts = %v", rec.Counts)
	}
}

// S09 (DEC-048): one runner serves many cases. PUT /mock/case starts a new case: the new plan
// replaces the old one and the recording starts empty, so one case's calls and consumed fixtures
// never count for the next. An invalid plan leaves no plan at all (fail closed).
func TestMockHolderNewCaseReplacesPlanAndRecording(t *testing.T) {
	h := &mockHolder{}
	mock := httptest.NewServer(h.serveMock())
	defer mock.Close()
	ctl := httptest.NewServer(h.serveControl())
	defer ctl.Close()

	post := func() int {
		resp, err := http.Post(mock.URL+"/payment_gateway/v1/charges", "application/json", strings.NewReader(`{"amount":1}`))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	put := func(path, body string) int {
		req, _ := http.NewRequest(http.MethodPut, ctl.URL+path, strings.NewReader(body))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	recording := func() mockrec.Recording {
		resp, err := http.Get(ctl.URL + "/mock/recording")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var rec mockrec.Recording
		if err := json.NewDecoder(resp.Body).Decode(&rec); err != nil {
			t.Fatal(err)
		}
		return rec
	}
	plan := `{"dependencies":[{"name":"payment_gateway","operations":{"charge":"POST /v1/charges"},
		"fixtures":[{"operation":"charge","times":1,"required":true,"response":{"status":200,"body":{"ok":true}}}]}]}`

	// Case 1: an unexpected pre-plan call, then the plan, then one planned call.
	if st := post(); st != mockrec.UnexpectedStatus {
		t.Fatalf("pre-plan status = %d", st)
	}
	if st := put("/mock/case", plan); st != http.StatusOK {
		t.Fatalf("case 1 plan = %d", st)
	}
	if st := post(); st != 200 {
		t.Fatalf("case 1 planned call = %d", st)
	}
	if st := post(); st != mockrec.UnexpectedStatus {
		t.Fatalf("case 1 second call (times exhausted) = %d", st)
	}

	// Case 2: a fresh plan, the fixture is available again, no call of case 1 is left.
	if st := put("/mock/case", plan); st != http.StatusOK {
		t.Fatalf("case 2 plan = %d", st)
	}
	if rec := recording(); len(rec.Calls) != 0 || rec.OK() {
		t.Fatalf("new case must start with no calls and an unconsumed fixture: calls=%+v ok=%v", rec.Calls, rec.OK())
	}
	if st := post(); st != 200 {
		t.Fatalf("case 2 planned call = %d, the fixture must be fresh", st)
	}
	if rec := recording(); len(rec.Calls) != 1 || rec.Calls[0].Seq != 1 || !rec.OK() {
		t.Fatalf("case 2 recording = %+v", rec)
	}

	// An invalid plan is refused and leaves no plan: the next call is unexpected.
	if st := put("/mock/case", `{"dependencies":[{"name":"g","operations":{"x":"bad"}}]}`); st != http.StatusBadRequest {
		t.Fatalf("invalid case plan = %d", st)
	}
	if st := post(); st != mockrec.UnexpectedStatus {
		t.Fatalf("call after a refused plan = %d, want unexpected", st)
	}
	if rec := recording(); len(rec.Calls) != 1 || !rec.Calls[0].Unexpected {
		t.Fatalf("after a refused plan the recording holds only the new unexpected call: %+v", rec.Calls)
	}
}

func TestMockHolderRejectsInvalidPlan(t *testing.T) {
	h := &mockHolder{}
	ctl := httptest.NewServer(h.serveControl())
	defer ctl.Close()
	req, _ := http.NewRequest(http.MethodPut, ctl.URL+"/mock/plan", strings.NewReader(`{"dependencies":[{"name":"g","operations":{"x":"bad"}}]}`))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d", resp.StatusCode)
	}
}
