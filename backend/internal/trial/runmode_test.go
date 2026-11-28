package trial

// Design §35.2 rule 4: "the report names the mode that ran". A case runner that reports its mode
// gets an INFO ledger entry for the attempt, which GET /report and the PDF show. A runner that
// does not report one is named as such, never guessed.

import (
	"context"
	"strings"
	"testing"

	"timemachine/backend/internal/judge"
)

type reportingRunner struct {
	*fakeRunner
	report RunReport
}

func (r reportingRunner) RunReported(ctx context.Context, req RunRequest) ([]judge.Run, RunReport, error) {
	runs, err := r.fakeRunner.Run(ctx, req)
	return runs, r.report, err
}

func ledgerRow(t *testing.T, fx *fixture, source string) (observed, result string) {
	t.Helper()
	observed = fx.scalar(`SELECT observed FROM evidence_ledger WHERE investigation_id = 'inv_1' AND source = $1`, source)
	result = fx.scalar(`SELECT result FROM evidence_ledger WHERE investigation_id = 'inv_1' AND source = $1`, source)
	return observed, result
}

func TestVerify_TheLedgerNamesTheModeTheCasesRanIn(t *testing.T) {
	fx := newFixture(t)
	fx.cfg.Runner = reportingRunner{fakeRunner: fx.runner, report: RunReport{Mode: "restart", Reason: "svc/handler.go adds the package-level variable seen"}}
	fx.build()
	fx.toVerify()
	fx.mustStage(StageVerify)
	observed, result := ledgerRow(t, fx, "case_runner attempt 1")
	if result != "INFO" || !strings.Contains(observed, "restart") || !strings.Contains(observed, "package-level variable seen") {
		t.Errorf("ledger = %q %q, want INFO naming the mode and why", result, observed)
	}
}

func TestVerify_ARunnerThatReportsNoModeIsNamedAsSuch(t *testing.T) {
	fx := newFixture(t)
	fx.toVerify()
	fx.mustStage(StageVerify)
	observed, result := ledgerRow(t, fx, "case_runner attempt 1")
	if result != "INFO" || !strings.Contains(observed, "not reported") {
		t.Errorf("ledger = %q %q", result, observed)
	}
}
