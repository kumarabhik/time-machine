package explorer

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/testdb"
)

var (
	t1 = strings.Repeat("a", 32) // orders -> payment-service, one failure in an incident
	t2 = strings.Repeat("b", 32) // payment-service only, newest
	t3 = strings.Repeat("c", 32) // only in the other project
)

func seedTraces(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := testdb.New(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql[:min(len(sql), 70)], err)
		}
	}
	exec(`INSERT INTO projects (id, name) VALUES ('prj_1', 'demo'), ('prj_2', 'other')`)
	for _, s := range []struct{ id, project, name string }{
		{"svc_pay", "prj_1", "payment-service"}, {"svc_ord", "prj_1", "orders"}, {"svc_x", "prj_2", "payment-service"},
	} {
		exec(`INSERT INTO repositories (id, project_id, provider, name, location) VALUES ($1, $2, 'local', $1, 'x')`, "rep_"+s.id, s.project)
		exec(`INSERT INTO services (id, project_id, repository_id, name, runtime, registration, registration_hash) VALUES ($1, $2, $3, $4, 'go', '{}', 'h')`,
			s.id, s.project, "rep_"+s.id, s.name)
	}
	t0 := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	for _, e := range []struct {
		id, project, svc, typ, trace string
		at                           int
		skew                         bool
	}{
		{"evt_1", "prj_1", "svc_ord", "http_request_completed", t1, 0, false},
		{"evt_2", "prj_1", "svc_pay", "http_request_failed", t1, 1, false},
		{"evt_3", "prj_1", "svc_pay", "http_request_completed", t1, 2, true},
		{"evt_4", "prj_1", "svc_pay", "http_request_completed", t2, 10, false},
		{"evt_5", "prj_1", "svc_pay", "http_request_failed", "", 5, false}, // no trace
		{"evt_x", "prj_2", "svc_x", "http_request_failed", t1, 1, false},   // same trace ID, other project
		{"evt_y", "prj_2", "svc_x", "http_request_failed", t3, 1, false},
	} {
		var trace any
		if e.trace != "" {
			trace = e.trace
		}
		exec(`INSERT INTO events (id, project_id, service_id, producer_id, source_event_id, event_type, schema_version, environment, trace_id,
				route_template, error_type, occurred_at, clock_skew, payload, payload_digest)
			VALUES ($1, $2, $3, 'p', $1, $4, 1, 'production', $5, 'POST /api/payments', NULLIF($6, ''), $7, $8, '{}',
				'sha256:0000000000000000000000000000000000000000000000000000000000000000')`,
			e.id, e.project, e.svc, e.typ, trace, map[bool]string{true: "runtime.Error"}[e.typ == "http_request_failed"], t0.Add(time.Duration(e.at)*time.Second), e.skew)
	}
	exec(`INSERT INTO incidents (id, project_id, service_id, environment, fingerprint, fingerprint_version, error_type, severity, first_seen, last_seen)
		VALUES ('inc_1', 'prj_1', 'svc_pay', 'production', 'fp', 1, 'e', 'high', now(), now()),
		       ('inc_2', 'prj_1', 'svc_pay', 'production', 'fp2', 1, 'e', 'high', now(), now()),
		       ('inc_x', 'prj_2', 'svc_x', 'production', 'fp', 1, 'e', 'high', now(), now())`)
	// evt_2 belongs to two incidents: it must still count as one event and one failure.
	exec(`INSERT INTO incident_events (incident_id, event_id) VALUES ('inc_1', 'evt_2'), ('inc_2', 'evt_2'), ('inc_x', 'evt_x')`)
	return pool
}

func TestTraceAcrossServices(t *testing.T) {
	s := &Service{Pool: seedTraces(t)}
	tr, err := s.Trace(context.Background(), "prj_1", t1)
	if err != nil {
		t.Fatal(err)
	}
	if tr.TraceID != t1 || !slices.Equal(tr.Services, []string{"orders", "payment-service"}) || len(tr.Events) != 3 || len(tr.Notes) == 0 {
		t.Fatalf("%+v", tr)
	}
	ids := []string{tr.Events[0].EventID, tr.Events[1].EventID, tr.Events[2].EventID}
	if !slices.Equal(ids, []string{"evt_1", "evt_2", "evt_3"}) {
		t.Fatalf("order %v (another project's event with the same trace ID must never appear)", ids)
	}
	if e := tr.Events[1]; e.Service != "payment-service" || e.ErrorType != "runtime.Error" || !slices.Equal(e.IncidentIDs, []string{"inc_1", "inc_2"}) || e.RouteTemplate != "POST /api/payments" {
		t.Errorf("failure event %+v", e)
	}
	if e := tr.Events[2]; !e.ClockSkew || len(e.IncidentIDs) != 0 {
		t.Errorf("skewed event %+v", e)
	}
}

func TestTraceNotFound(t *testing.T) {
	s := &Service{Pool: seedTraces(t)}
	for _, id := range []string{strings.Repeat("d", 32), t3} { // unknown; only in another project
		if _, err := s.Trace(context.Background(), "prj_1", id); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v", id[:4], err)
		}
	}
	for _, id := range []string{"", "abc", strings.Repeat("A", 32), strings.Repeat("a", 33), strings.Repeat("g", 32)} {
		if _, err := s.Trace(context.Background(), "prj_1", id); !errors.Is(err, ErrInvalid) {
			t.Errorf("trace %q: %v", id, err)
		}
	}
}

func TestRecentTraces(t *testing.T) {
	s := &Service{Pool: seedTraces(t)}
	l, err := s.Traces(context.Background(), "prj_1", 20)
	if err != nil {
		t.Fatal(err)
	}
	if l.ProjectID != "prj_1" || len(l.Items) != 2 || l.Items[0].TraceID != t2 || l.Items[1].TraceID != t1 {
		t.Fatalf("%+v", l)
	}
	one := l.Items[1]
	if one.Events != 3 || one.Failures != 1 || !slices.Equal(one.Services, []string{"orders", "payment-service"}) ||
		!slices.Equal(one.IncidentIDs, []string{"inc_1", "inc_2"}) || !one.LastSeen.After(one.FirstSeen) {
		t.Errorf("t1 %+v", one)
	}
	if l, err := s.Traces(context.Background(), "prj_1", 1); err != nil || len(l.Items) != 1 || l.Items[0].TraceID != t2 {
		t.Errorf("limit 1: %+v %v", l, err)
	}
	if _, err := s.Traces(context.Background(), "prj_1", MaxTraces); err != nil {
		t.Errorf("limit %d: %v", MaxTraces, err)
	}
	for _, n := range []int{0, -1, MaxTraces + 1} {
		if _, err := s.Traces(context.Background(), "prj_1", n); !errors.Is(err, ErrInvalid) {
			t.Errorf("limit %d: %v", n, err)
		}
	}
	if l, err := s.Traces(context.Background(), "prj_2", 20); err != nil || len(l.Items) != 2 {
		t.Errorf("the other project sees its own traces only: %+v %v", l, err)
	}
}
