package tmsdk_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"

	tmsdk "timemachine/sdk"
)

// TestContract_EventMatchesOpenAPIIngestEvent guards the SDK against drifting from
// contracts/openapi.yaml (design doc §30.3: contracts are the single source of truth).
func TestContract_EventMatchesOpenAPIIngestEvent(t *testing.T) {
	doc, err := openapi3.NewLoader().LoadFromFile("../../contracts/openapi.yaml")
	if err != nil {
		t.Fatalf("load openapi: %v", err)
	}
	if err := doc.Validate(context.Background()); err != nil {
		t.Fatalf("openapi invalid: %v", err)
	}
	schemaRef, ok := doc.Components.Schemas["IngestEvent"]
	if !ok {
		t.Fatal("IngestEvent schema missing from openapi.yaml")
	}

	sink := &memSink{}
	h := tmsdk.Recover(newConfig(sink))(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		_ = calculateInstallment(1000, 0)
	}))
	req := httptest.NewRequest(http.MethodPost, "/api/payments?debug=1", strings.NewReader(`{"amount":1000,"installments":0}`))
	req.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(httptest.NewRecorder(), req)

	events := sink.all()
	if len(events) != 1 {
		t.Fatalf("got %d events", len(events))
	}
	raw, err := json.Marshal(events[0])
	if err != nil {
		t.Fatal(err)
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatal(err)
	}
	if err := schemaRef.Value.VisitJSON(value); err != nil {
		t.Fatalf("SDK event does not match IngestEvent: %v\nevent: %s", err, raw)
	}

	// The batch wrapper must match IngestEventBatch as well.
	batch := map[string]any{"events": []any{value}}
	if err := doc.Components.Schemas["IngestEventBatch"].Value.VisitJSON(batch); err != nil {
		t.Fatalf("batch does not match IngestEventBatch: %v", err)
	}
}
