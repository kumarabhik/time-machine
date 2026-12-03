// Package evaluation computes the §23.2 evaluation metrics of a project from what is stored
// (P2-19). It reports only what the data supports: rates are k of n with an exact 95%
// Clopper-Pearson interval, durations give n, median, min and max (p95 only from 20 values),
// replay and live are never pooled, and a metric the stored data cannot support is listed as
// not measured with the reason. Statements match scripts/eval/stats.py (CC1).
package evaluation

import (
	"context"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/reprotrial"
)

// Rate is k of n with its exact interval. Rate and the bounds are nil when n is 0.
type Rate struct {
	Metric, Mode string
	K, N         int
	Rate         *float64
	CILow        *float64
	CIHigh       *float64
	Statement    string
}

// Distribution summarizes values. Every number is nil when there are none; P95 only from 20.
type Distribution struct {
	Metric, Mode, Unit string
	N                  int
	Median, Min, Max   *float64
	P95                *float64
	Statement          string
}

// Gap is a §23.2 metric the stored data cannot support.
type Gap struct {
	Metric, Reason string
}

// Summary is a project's evaluation.
type Summary struct {
	ProjectID      string
	GeneratedAt    time.Time
	Investigations int
	Rates          []Rate
	Distributions  []Distribution
	NotMeasured    []Gap
	Caveats        []string
}

// MinForP95 is the smallest sample with a p95 (CC1, DEC-055: no p95 from fewer values).
const MinForP95 = 20

// modes are the LLM modes, never pooled.
var modes = []string{"replay", "live"}

var gaps = []Gap{
	{"false_validation_rate", "needs patches labelled incorrect by hand; stored investigations carry no such label. The Judge's golden suite measures it (tests/golden, docs/EVALUATION.md)."},
	{"root_cause_accuracy", "needs the known cause of each incident; stored investigations carry no ground truth."},
	{"sandbox_startup", "provision-to-ready time is not stored per run; only the whole run's duration is."},
	{"cost_usd", "spend is not tracked; provider requests per investigation are shown instead."},
	{"cleanup_reliability", "the cleanup outcome of a run is not stored; the reaper acts on live containers only."},
	{"capture_overhead", "needs a benchmark of the service with and without the SDK; none is stored."},
}

var caveats = []string{
	"Every stored investigation of the project counts, demo runs included; this is a record of what ran, not a benchmark against ground truth (§23.2).",
	"The mode is the investigation's llm_mode, which the API records at start; a run with live agents set per role on the worker (LLM_MODE_<ROLE>) is counted under that recorded mode.",
	"Replay answers come from recordings of real model calls, so replay rates measure the pipeline and the Judge, not the model.",
}

// RateOf builds a rate and its statement.
func RateOf(metric, mode string, k, n int) Rate {
	r := Rate{Metric: metric, Mode: mode, K: k, N: n}
	if n <= 0 {
		r.Statement = fmt.Sprintf("no data (%d of %d)", k, n)
		return r
	}
	v := float64(k) / float64(n)
	lo, hi := reprotrial.ClopperPearson(k, n)
	r.Rate, r.CILow, r.CIHigh = &v, &lo, &hi
	r.Statement = fmt.Sprintf("%d of %d (%.0f%%, 95%% CI %.1f%% to %.1f%%)", k, n, 100*v, 100*lo, 100*hi)
	return r
}

// DistributionOf summarizes values (unit "seconds" or "requests").
func DistributionOf(metric, mode, unit string, values []float64) Distribution {
	d := Distribution{Metric: metric, Mode: mode, Unit: unit, N: len(values)}
	if len(values) == 0 {
		d.Statement = "no data (n = 0)"
		return d
	}
	s := append([]float64(nil), values...)
	sort.Float64s(s)
	mid := len(s) / 2
	median := s[mid]
	if len(s)%2 == 0 {
		median = (s[mid-1] + s[mid]) / 2
	}
	lo, hi := s[0], s[len(s)-1]
	d.Median, d.Min, d.Max = &median, &lo, &hi
	suffix := map[string]string{"seconds": " s", "requests": " requests"}[unit]
	d.Statement = fmt.Sprintf("n = %d, median %.1f%s, min %.1f%s, max %.1f%s", len(s), median, suffix, lo, suffix, hi, suffix)
	if len(s) >= MinForP95 {
		p := s[int(math.Ceil(0.95*float64(len(s))))-1] // nearest rank
		d.P95 = &p
		d.Statement += fmt.Sprintf(", p95 %.1f%s", p, suffix)
	}
	return d
}

// Service computes summaries.
type Service struct {
	Pool *pgxpool.Pool
	Now  func() time.Time
}

// Summary computes the project's evaluation from its stored investigations. The caller checks
// that the project is the caller's; another project's data is never read here.
func (s *Service) Summary(ctx context.Context, projectID string) (Summary, error) {
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	out := Summary{ProjectID: projectID, GeneratedAt: now().UTC(), NotMeasured: slices.Clone(gaps), Caveats: slices.Clone(caveats)}
	scope := ` FROM investigations i JOIN incidents inc ON inc.id = i.incident_id WHERE inc.project_id = $1`

	var matched, attempted int
	if err := s.Pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE i.reproduction_status = 'MATCHED'),
			count(*) FILTER (WHERE i.reproduction_status <> 'NOT_ATTEMPTED')`+scope, projectID).Scan(&out.Investigations, &matched, &attempted); err != nil {
		return Summary{}, fmt.Errorf("evaluation: reproduction: %w", err)
	}
	out.Rates = append(out.Rates, RateOf("reproduction_rate", "all", matched, attempted))

	// A repair was attempted when a patch was judged; it succeeded when the latest attempt's verdict is PROVEN.
	for _, mode := range modes {
		var k, n int
		if err := s.Pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE latest.verdict = 'PROVEN'), count(*)
			FROM investigations i JOIN incidents inc ON inc.id = i.incident_id
			JOIN LATERAL (SELECT v.verdict FROM verdicts v WHERE v.investigation_id = i.id AND v.patch_id IS NOT NULL
				ORDER BY v.attempt_number DESC LIMIT 1) latest ON true
			WHERE inc.project_id = $1 AND i.llm_mode = $2`, projectID, mode).Scan(&k, &n); err != nil {
			return Summary{}, fmt.Errorf("evaluation: repairs: %w", err)
		}
		out.Rates = append(out.Rates, RateOf("repair_success_rate", mode, k, n))
	}

	for _, mode := range modes {
		durations, err := s.floats(ctx, `SELECT extract(epoch FROM i.completed_at - i.started_at)::float8`+scope+
			` AND i.llm_mode = $2 AND i.started_at IS NOT NULL AND i.completed_at IS NOT NULL AND i.completed_at >= i.started_at`, projectID, mode)
		if err != nil {
			return Summary{}, fmt.Errorf("evaluation: durations: %w", err)
		}
		out.Distributions = append(out.Distributions, DistributionOf("investigation_duration", mode, "seconds", durations))
	}
	for _, mode := range modes {
		requests, err := s.floats(ctx, `SELECT sum(b.amount)::float8 FROM budget_reservations b
			JOIN investigations i ON i.id = b.investigation_id JOIN incidents inc ON inc.id = i.incident_id
			WHERE inc.project_id = $1 AND i.llm_mode = $2 AND b.resource = 'provider_requests' AND b.state IN ('used', 'uncertain')
			GROUP BY b.investigation_id`, projectID, mode)
		if err != nil {
			return Summary{}, fmt.Errorf("evaluation: provider requests: %w", err)
		}
		out.Distributions = append(out.Distributions, DistributionOf("provider_requests_per_investigation", mode, "requests", requests))
	}
	return out, nil
}

func (s *Service) floats(ctx context.Context, sql string, args ...any) ([]float64, error) {
	rows, err := s.Pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []float64
	for rows.Next() {
		var v float64
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// String lists every statement of the summary, one per line (logs and test output).
func (s Summary) String() string {
	var b strings.Builder
	for _, r := range s.Rates {
		fmt.Fprintf(&b, "%s %s: %s\n", r.Metric, r.Mode, r.Statement)
	}
	for _, d := range s.Distributions {
		fmt.Fprintf(&b, "%s %s: %s\n", d.Metric, d.Mode, d.Statement)
	}
	return b.String()
}
