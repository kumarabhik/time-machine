package httpapi_test

// P2-21 step 5 (design §18.2 "Audit investigation starts, sensitive artifact reads, tool calls and
// external approvals"): a successful audited operation leaves one audit_events row naming the
// actor, the action and the resource; a refused or failed one leaves none.

import (
	"context"
	"net/http"
	"testing"
)

type auditRow struct{ actor, action, rtype, rid, investigation string }

func TestAuditedOperationsLeaveOneRowEach(t *testing.T) {
	ts, inc := demoAPI(t, guestDefaults())
	pool := poolFor(t, ts)
	ctx := context.Background()
	count := func() int {
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	last := func() auditRow {
		var r auditRow
		if err := pool.QueryRow(ctx, `SELECT COALESCE(actor_id, ''), action, resource_type, COALESCE(resource_id, ''), COALESCE(metadata->>'investigation_id', '')
			FROM audit_events ORDER BY occurred_at DESC, id DESC LIMIT 1`).Scan(&r.actor, &r.action, &r.rtype, &r.rid, &r.investigation); err != nil {
			t.Fatal(err)
		}
		return r
	}
	before := count()
	call(t, ts, http.MethodGet, "/api/v1/projects/prj_demo/incidents", adminToken, nil)
	if count() != before {
		t.Error("an ordinary read was audited")
	}

	r := startInvestigation(t, ts, inc, "k-audit", adminToken, `{"mode":"reproduce_only"}`)
	if r.status != http.StatusAccepted {
		t.Fatalf("start = %d %v", r.status, r.body)
	}
	id := r.body["investigation_id"].(string)
	if got := last(); got != (auditRow{"usr_admin", "StartInvestigation", "incident", inc, id}) {
		t.Errorf("start audit = %+v", got)
	}
	for _, path := range []string{"/manifest", "/report", "/certificate.pdf", "/export?format=go"} {
		n := count()
		res := call(t, ts, http.MethodGet, "/api/v1/investigations/"+id+path, adminToken, nil)
		switch {
		case res.status >= 200 && res.status < 300:
			if count() != n+1 || last().rid != id || last().rtype != "investigation" {
				t.Errorf("%s (%d): audit rows %d -> %d, last %+v", path, res.status, n, count(), last())
			}
		default:
			if count() != n {
				t.Errorf("%s answered %d and was still audited", path, res.status)
			}
		}
	}
	n := count()
	if res := call(t, ts, http.MethodPost, "/api/v1/investigations/"+id+"/cancel", adminToken, nil); res.status != http.StatusAccepted {
		t.Fatalf("cancel = %d", res.status)
	}
	if count() != n+1 || last().action != "CancelInvestigation" {
		t.Errorf("cancel audit: %d -> %d, %+v", n, count(), last())
	}
	n = count()
	if res := call(t, ts, http.MethodGet, "/api/v1/investigations/inv_missing/manifest", adminToken, nil); res.status != http.StatusNotFound || count() != n {
		t.Errorf("a 404 read was audited (%d, rows %d -> %d)", res.status, n, count())
	}
	if res := startInvestigation(t, ts, inc, "k-audit-2", "nobody", `{"mode":"reproduce_only"}`); res.status != http.StatusUnauthorized || count() != n {
		t.Errorf("an unauthenticated start was audited (%d)", res.status)
	}
}
