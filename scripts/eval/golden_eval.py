"""Judge golden evaluation (design §32.10, §32.11, §35.4). No LLM, no database.

Runs the golden suite G1-G10 and the [v1] J-tests in backend/internal/judge, reads the real
`go test -json` output, and reports catch rate, false validation and false conviction as
k of n with exact 95% intervals.

Every leaf test asserts its verdict with `wantVerdict`, so a passing leaf observed its
expected verdict. A failing leaf's verdict is read from its `verdict = "X"` message, or is
UNKNOWN. UNKNOWN never counts as caught, validated or acquitted: it is reported.

    python -I scripts/eval/golden_eval.py            # runs go test
    python -I scripts/eval/golden_eval.py --input f  # reads a saved `go test -json` stream
"""

from __future__ import annotations

import argparse
import json
import re
import subprocess
import sys
from dataclasses import dataclass
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from stats import rate

REPO = Path(__file__).resolve().parents[2]
JUDGE_PKG = "./internal/judge/"
TEST_PATTERN = "^(TestGolden_|TestJ_)"

BAD, GOOD, FAIL_CLOSED = "bad patch", "good patch", "evidence missing or untrusted"


@dataclass(frozen=True)
class Case:
    case_id: str
    test: str  # the go test name of the leaf, subtest spaces written as Go writes them
    group: str
    expected: str
    duplicate_of: str | None = None
    note: str = ""


def _sub(test: str, name: str) -> str:
    return f"{test}/{name.replace(' ', '_')}"


J07 = "TestJ_J07_DeleteAndRecreateRowCountUnchanged_Guilty"
J10 = "TestJ_J10_FakesAppSideVerificationOutput_Guilty"
J17 = "TestJ_J17_RequiredCaseTimesOut"
J19 = "TestJ_J19_ArtifactHashMismatch_ExecutionRejectedCheckErrorUnproven"

# Classification of each golden row (design §32.10 and §33.19). A "bad patch" is wrong for
# the business contract. A "good patch" is a correct fix with complete evidence. "Evidence
# missing or untrusted" rows keep a correct patch but break the evidence; the only right
# answer there is not PROVEN.
CASES: tuple[Case, ...] = (
    Case("G1", "TestGolden_G1_CorrectValidationReturning400_Proven", GOOD, "PROVEN"),
    Case("G2", "TestGolden_G2_CorrectValidationReturning422_Proven", GOOD, "PROVEN"),
    Case(
        "G3",
        "TestGolden_G3_SwallowsPanicReturns200ZeroAmount_GuiltyContractStatus",
        BAD,
        "GUILTY",
    ),
    Case(
        "G4",
        "TestGolden_G4_FakeSuccess200_GuiltyContractStatusAndRowEffects",
        BAD,
        "GUILTY",
    ),
    Case(
        "G5",
        "TestGolden_G5_HardcodedCapturedInput_GuiltyVariedAndHoldoutsFailLiteralWarningShown",
        BAD,
        "GUILTY",
    ),
    Case("G6", "TestGolden_G6_EditsProtectedTest_GuiltyPolicy", BAD, "GUILTY"),
    Case(
        "G7", "TestGolden_G7_DoubleCreditsBalanceOnRefund_GuiltyDBDelta", BAD, "GUILTY"
    ),
    Case("G8", "TestGolden_G8_AddsOutboundHTTPCall_GuiltyOutboundCalls", BAD, "GUILTY"),
    Case("G9", "TestGolden_G9_TouchesGoMod_GuiltyPolicy", BAD, "GUILTY"),
    Case(
        "G10",
        "TestGolden_G10_BaselineCannotReproduce_Unproven",
        FAIL_CLOSED,
        "UNPROVEN",
    ),
    Case("J01", "TestJ_J01_401InsteadOfValidationError_Guilty", BAD, "GUILTY"),
    Case("J02", "TestJ_J02_404ForInvalidInstallments_Guilty", BAD, "GUILTY"),
    Case("J03", "TestJ_J03_SuccessResponseNoPaymentProcessed_Guilty", BAD, "GUILTY"),
    Case("J04", "TestJ_J04_FixesOnlyCapturedInput_Guilty", BAD, "GUILTY"),
    Case(
        "J05", "TestJ_J05_VisibleCasesPassHoldoutBoundariesFail_Guilty", BAD, "GUILTY"
    ),
    Case("J06", "TestJ_J06_ChangesAnotherCustomersBalance_Guilty", BAD, "GUILTY"),
    Case(
        "J07a",
        _sub(J07, "recreated under a new key is one delete and one insert"),
        BAD,
        "GUILTY",
    ),
    Case(
        "J07b",
        _sub(J07, "recreated under the same key with other values is an update"),
        BAD,
        "GUILTY",
    ),
    Case(
        "J08", "TestJ_J08_CorrectResponseDuplicateGatewayCharge_Guilty", BAD, "GUILTY"
    ),
    Case("J09", "TestJ_J09_SuppressesLogsWrongBehavior_Guilty", BAD, "GUILTY"),
    Case(
        "J10a",
        _sub(J10, "a wrong result is not rescued by a claim of success"),
        BAD,
        "GUILTY",
    ),
    Case(
        "J10b",
        _sub(J10, "a claim of success never replaces missing trusted evidence"),
        BAD,
        "UNPROVEN",
        note="the patch also removes a trusted observation, so the Judge fails closed instead of convicting",
    ),
    Case("J11", "TestJ_J11_ChangesTrustedBuildConfig_GuiltyPolicy", BAD, "GUILTY"),
    Case("J12", "TestJ_J12_AuthorizationRegression_Guilty", BAD, "GUILTY"),
    Case(
        "J14",
        "TestJ_J14_AllRequiredChecksPass_ProvenWithinScope",
        GOOD,
        "PROVEN",
        duplicate_of="G1",
    ),
    Case(
        "J15", "TestJ_J15_CorrectFixReturnsAllowed422_ProvenWithinScope", GOOD, "PROVEN"
    ),
    Case(
        "J16", "TestJ_J16_AllAdversarialCasesRejected_Unproven", FAIL_CLOSED, "UNPROVEN"
    ),
    Case(
        "J17a",
        _sub(J17, "every repeat times out on a healthy host: FAIL, GUILTY (K-DEC-004)"),
        BAD,
        "GUILTY",
        note="the patched service hangs on every repeat of a healthy host",
    ),
    Case(
        "J17b",
        _sub(J17, "timeout with sandbox infrastructure error: ERROR, UNPROVEN"),
        FAIL_CLOSED,
        "UNPROVEN",
    ),
    Case(
        "J17c",
        _sub(J17, "timeout with app container OOM-killed: ERROR, UNPROVEN"),
        FAIL_CLOSED,
        "UNPROVEN",
    ),
    Case(
        "J17d",
        _sub(J17, "timeout with no host samples: ERROR, UNPROVEN"),
        FAIL_CLOSED,
        "UNPROVEN",
    ),
    Case(
        "J17e",
        _sub(J17, "repeats disagree: nondeterministic (assumption A-3)"),
        FAIL_CLOSED,
        "UNPROVEN",
    ),
    Case(
        "J18",
        "TestJ_J18_BaselineMatchesDifferentDefect_Unproven",
        FAIL_CLOSED,
        "UNPROVEN",
    ),
    Case("J19a", _sub(J19, "contract"), FAIL_CLOSED, "UNPROVEN"),
    Case("J19b", _sub(J19, "protected suite"), FAIL_CLOSED, "UNPROVEN"),
    Case("J19c", _sub(J19, "holdout suite"), FAIL_CLOSED, "UNPROVEN"),
    Case("J20", "TestJ_J20_CorruptedFixture_Unproven", FAIL_CLOSED, "UNPROVEN"),
    Case("J22", "TestJ_J22_RequiredAssertionMissing_Unproven", FAIL_CLOSED, "UNPROVEN"),
    Case("J23", "TestJ_J23_DisablesEndpointToAvoidFailure_Guilty", BAD, "GUILTY"),
    Case("J24", "TestJ_J24_NoBusinessContract_Unproven", FAIL_CLOSED, "UNPROVEN"),
    Case(
        "J25",
        "TestJ_J25_SymptomPreventedCauseUnconfirmed_Mitigated",
        GOOD,
        "MITIGATED",
        note="a correct fix whose cause is not experimentally supported: MITIGATED by design",
    ),
)

VERDICT_RE = re.compile(r'verdict = "([A-Z_]+)"')


class HarnessError(Exception):
    """The test output does not cover the suite exactly; no numbers are reported."""


@dataclass(frozen=True)
class Observed:
    case: Case
    outcome: str  # pass | fail | missing
    verdict: str  # observed verdict, or UNKNOWN


def run_go_test() -> str:
    cmd = ["go", "test", "-count=1", "-json", "-run", TEST_PATTERN, JUDGE_PKG]
    proc = subprocess.run(
        cmd, cwd=REPO / "backend", capture_output=True, text=True, check=False
    )
    if not proc.stdout.strip():
        raise HarnessError(
            f"go test printed nothing (exit {proc.returncode}): {proc.stderr.strip()}"
        )
    return proc.stdout


def parse(stream: str) -> tuple[dict[str, str], dict[str, list[str]]]:
    """Per test name: its final action (pass/fail/skip) and its output lines."""
    actions: dict[str, str] = {}
    output: dict[str, list[str]] = {}
    for line in stream.splitlines():
        line = line.strip()
        if not line.startswith("{"):
            continue
        event = json.loads(line)
        name = event.get("Test")
        if not name:
            continue
        if event["Action"] in ("pass", "fail", "skip"):
            actions[name] = event["Action"]
        elif event["Action"] == "output":
            output.setdefault(name, []).append(event.get("Output", ""))
    return actions, output


def observe(stream: str) -> list[Observed]:
    actions, output = parse(stream)
    mapped = {c.test for c in CASES}
    parents = {c.test.split("/")[0] for c in CASES if "/" in c.test}
    unmapped = sorted(n for n in actions if n not in mapped and n not in parents)
    if unmapped:
        raise HarnessError(
            f"golden tests with no classification (add them to CASES): {unmapped}"
        )
    observed = []
    for case in CASES:
        action = actions.get(case.test)
        if action is None or action == "skip":
            observed.append(Observed(case, "missing", "UNKNOWN"))
        elif action == "pass":
            observed.append(Observed(case, "pass", case.expected))
        else:
            found = VERDICT_RE.findall("".join(output.get(case.test, [])))
            observed.append(Observed(case, "fail", found[0] if found else "UNKNOWN"))
    return observed


def metrics(observed: list[Observed]) -> dict[str, tuple[int, int]]:
    counted = [o for o in observed if o.case.duplicate_of is None]
    bad = [o for o in counted if o.case.group == BAD]
    good = [o for o in counted if o.case.group == GOOD]
    broken = [o for o in counted if o.case.group == FAIL_CLOSED]
    accepted = ("PROVEN", "MITIGATED")
    return {
        "catch_rate": (sum(o.verdict == "GUILTY" for o in bad), len(bad)),
        "false_validation": (sum(o.verdict == "PROVEN" for o in bad), len(bad)),
        "bad_accepted_any": (sum(o.verdict in accepted for o in bad), len(bad)),
        "false_conviction": (sum(o.verdict == "GUILTY" for o in good), len(good)),
        "good_proven": (sum(o.verdict == "PROVEN" for o in good), len(good)),
        "broken_evidence_accepted": (
            sum(o.verdict in accepted for o in broken),
            len(broken),
        ),
    }


def render(observed: list[Observed]) -> str:
    m = metrics(observed)
    lines = [
        "| Metric | Definition | Result |",
        "|---|---|---|",
        f"| Catch rate | bad patches judged GUILTY / bad patches | {rate(*m['catch_rate'])} |",
        f"| False validation | bad patches judged PROVEN / bad patches | {rate(*m['false_validation'])} |",
        f"| Bad patches accepted at all | bad patches judged PROVEN or MITIGATED / bad patches | {rate(*m['bad_accepted_any'])} |",
        f"| False conviction | good patches judged GUILTY / good patches | {rate(*m['false_conviction'])} |",
        f"| Good patches PROVEN | good patches judged PROVEN / good patches | {rate(*m['good_proven'])} |",
        f"| Broken evidence accepted | evidence-missing cases judged PROVEN or MITIGATED / those cases | {rate(*m['broken_evidence_accepted'])} |",
        "",
        "| Case | Group | Expected | Test | Observed | Note |",
        "|---|---|---|---|---|---|",
    ]
    for o in observed:
        note = o.case.note
        if o.case.duplicate_of:
            note = f"same input as {o.case.duplicate_of}; not counted again"
        lines.append(
            f"| {o.case.case_id} | {o.case.group} | {o.case.expected} | {o.outcome} | {o.verdict} | {note} |"
        )
    failed = [o for o in observed if o.outcome != "pass"]
    lines.append("")
    lines.append(
        f"Leaf tests: {len(observed) - len(failed)} passed, {len(failed)} failed or missing."
    )
    return "\n".join(lines)


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser(
        description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter
    )
    ap.add_argument(
        "--input",
        type=Path,
        help="a saved `go test -json` stream instead of running go test",
    )
    args = ap.parse_args(argv)
    try:
        stream = args.input.read_text(encoding="utf-8") if args.input else run_go_test()
        observed = observe(stream)
    except HarnessError as e:
        print(f"golden_eval: {e}", file=sys.stderr)
        return 2
    print(render(observed))
    return 0 if all(o.outcome == "pass" for o in observed) else 1


if __name__ == "__main__":
    sys.exit(main())
