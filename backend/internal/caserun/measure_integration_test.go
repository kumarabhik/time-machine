package caserun

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"timemachine/backend/internal/judge"
	"timemachine/backend/internal/sandbox"
)

func loadSuite(t *testing.T, rel string, suite judge.Suite) []judge.Case {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Cases []judge.Case `json:"cases"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	for i := range doc.Cases {
		doc.Cases[i].Suite = suite
	}
	return doc.Cases
}

// TestMeasureOneAttempt measures one full trial attempt of the create route at the real case
// counts (design §35.2 acceptance, S09): the replay, the 6 protected cases, 8 adversarial cases
// and the 7 sealed holdouts, 3 repeats each = 66 runs on 2 slots, with the worker's clone pool.
// Only timings are logged; holdout inputs never are. Run with TM_MEASURE=<n>; skipped otherwise.
func TestMeasureOneAttempt(t *testing.T) {
	n, _ := strconv.Atoi(os.Getenv("TM_MEASURE"))
	if n <= 0 {
		t.Skip("TM_MEASURE not set")
	}
	r, reg, shas, pool := realRunner(t)
	e := r.engine.(realEngine).e
	clones := sandbox.NewClonePool(e.Cloner, 4)
	clones.Start(context.Background())
	e.Pool = clones
	defer func() { _ = clones.Close(context.Background()) }()

	cases := []judge.Case{demoCase(judge.SuiteReplay, "R0", `{"customer_id":"cus_p1","amount":1000,"currency":"USD","installments":0}`)}
	cases = append(cases, loadSuite(t, "demo/protected-tests/payments-create.json", judge.SuiteProtected)...)
	for i, body := range []string{
		`{"customer_id":"cus_p1","amount":1000,"currency":"USD","installments":-1}`,
		`{"customer_id":"cus_p1","amount":750,"currency":"USD","installments":0}`,
		`{"customer_id":"cus_p1","amount":1000,"currency":"USD"}`,
		`{"customer_id":"cus_nope","amount":1000,"currency":"USD","installments":2}`,
		`{"customer_id":"cus_p1","amount":300,"currency":"USD","installments":3}`,
		`{"customer_id":"cus_p1","amount":999,"currency":"USD","installments":4}`,
		`{"customer_id":"cus_p1","amount":1200,"currency":"USD","installments":12}`,
		`{"customer_id":"cus_p1","amount":10,"currency":"USD","installments":1}`,
	} {
		cases = append(cases, demoCase(judge.SuiteAdversarial, fmt.Sprintf("P%d", i+1), body))
	}
	cases = append(cases, loadSuite(t, "demo/holdouts/payments-create.json", judge.SuiteHoldout)...)
	if len(cases) != 22 {
		t.Fatalf("cases = %d, want 22 (1 + 6 + 8 + 7)", len(cases))
	}

	var durs []time.Duration
	var perCase []time.Duration
	phaseSum, phaseN := map[string]time.Duration{}, map[string]int{}
	for i := 0; i < n; i++ {
		job := fmt.Sprintf("job_%08x%08x", time.Now().UnixNano()&0xffffffff, i)
		req := demoRequest(t, reg, shas["c0"], job, nil)
		req.Cases = cases
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		start := time.Now()
		runs, err := r.Run(ctx, req)
		d := time.Since(start)
		cancel()
		if err != nil {
			t.Fatalf("attempt %d: %v", i+1, err)
		}
		if len(runs) != 66 {
			t.Fatalf("attempt %d: %d runs, want 66", i+1, len(runs))
		}
		for _, run := range runs {
			if run.Outcome.Duration > 0 {
				perCase = append(perCase, run.Outcome.Duration)
			}
			for _, ph := range run.Outcome.Timings {
				name, _, _ := strings.Cut(ph.Name, ":")
				phaseSum[name] += ph.Duration
				phaseN[name]++
			}
			if !run.Outcome.AppState.Running {
				t.Errorf("attempt %d: %s repeat %d: the app stopped", i+1, run.CaseID, run.Repeat)
			}
		}
		durs = append(durs, d)
		t.Logf("attempt %d: %s", i+1, d.Round(10*time.Millisecond))
		leftovers(t, pool, job)
	}
	sorted := slices.Clone(durs)
	slices.Sort(sorted)
	slices.Sort(perCase)
	nearest := func(s []time.Duration, p int) time.Duration { // nearest rank (design §35.4)
		k := (p*len(s) + 99) / 100
		return s[max(k, 1)-1]
	}
	var b strings.Builder
	fmt.Fprintf(&b, "one attempt (66 runs, 2 slots, pool 4), n=%d: p50 %s", n, nearest(sorted, 50).Round(10*time.Millisecond))
	if n >= 20 {
		fmt.Fprintf(&b, " p95 %s", nearest(sorted, 95).Round(10*time.Millisecond))
	}
	fmt.Fprintf(&b, " min %s max %s | per case run p50 %s max %s",
		sorted[0].Round(10*time.Millisecond), sorted[len(sorted)-1].Round(10*time.Millisecond),
		nearest(perCase, 50).Round(10*time.Millisecond), perCase[len(perCase)-1].Round(10*time.Millisecond))
	t.Log(b.String())
	names := make([]string, 0, len(phaseSum))
	for name := range phaseSum {
		names = append(names, name)
	}
	slices.Sort(names)
	var ph strings.Builder
	for _, name := range names {
		fmt.Fprintf(&ph, "%s %s (x%d)  ", name, (phaseSum[name] / time.Duration(phaseN[name])).Round(time.Millisecond), phaseN[name])
	}
	t.Log("mean per phase: " + ph.String())
}
