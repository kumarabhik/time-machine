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
