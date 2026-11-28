package judge

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The stored verdict document is the Judge document plus scope and certificate (R6.15). Since
// DEC-046 the schema lists both keys, so the whole stored document is validated before it is
// written, not only the Judge part (FC-11).
func TestMarshalStored_ValidatesTheWholeStoredDocument(t *testing.T) {
	schema, err := os.ReadFile(filepath.Join("..", "..", "..", "contracts", "verdict.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	dv, err := NewDocumentValidator(schema)
	if err != nil {
		t.Fatal(err)
	}
	const svc, route = "payment-service", "POST /api/payments"
	v := evaluateWorld(t, createWorld(t, 422), nil).Verdict

	t.Run("scope and certificate are stored and the whole document validates", func(t *testing.T) {
		b, err := dv.MarshalStored(v, ScopeOf(v, svc, route), CertificateOf(v, svc, route, nil))
		if err != nil {
			t.Fatalf("MarshalStored: %v", err)
		}
		validateAgainstSchema(t, schema, b)
		var doc map[string]json.RawMessage
		if err := json.Unmarshal(b, &doc); err != nil {
			t.Fatal(err)
		}
		var scope string
		if err := json.Unmarshal(doc["scope"], &scope); err != nil || !strings.Contains(scope, route) {
			t.Errorf("scope = %s (%v)", doc["scope"], err)
		}
		var cert Certificate
		if err := json.Unmarshal(doc["certificate"], &cert); err != nil || cert.ProductionDeployment != "not performed" {
			t.Errorf("certificate = %s (%v)", doc["certificate"], err)
		}
		if _, ok := doc["verdict_id"]; !ok {
			t.Error("the Judge document's own keys must stay")
		}
	})
	t.Run("an empty scope is refused", func(t *testing.T) {
		if _, err := dv.MarshalStored(v, "", CertificateOf(v, svc, route, nil)); err == nil {
			t.Error("an empty scope must fail the schema")
		}
	})
	t.Run("a certificate claiming a production deployment is refused", func(t *testing.T) {
		c := CertificateOf(v, svc, route, nil)
		c.ProductionDeployment = "performed"
		if _, err := dv.MarshalStored(v, ScopeOf(v, svc, route), c); err == nil {
			t.Error("the certificate must never claim a production deployment")
		}
	})
	t.Run("an invalid Judge document is refused", func(t *testing.T) {
		bad := v
		bad.Verdict = "MAYBE"
		if _, err := dv.MarshalStored(bad, ScopeOf(v, svc, route), CertificateOf(v, svc, route, nil)); err == nil {
			t.Error("an invalid verdict value must fail the schema")
		}
	})
	t.Run("no validator fails closed", func(t *testing.T) {
		var none *DocumentValidator
		if _, err := none.MarshalStored(v, "scope", CertificateOf(v, svc, route, nil)); err == nil {
			t.Error("a nil validator must refuse")
		}
	})
}
