"""Tests for scripts/eval: the exact interval and the golden-output reader.

python -I -m unittest discover -s tests/eval -v
"""

from __future__ import annotations

import io
import json
import sys
import tempfile
import unittest
from contextlib import redirect_stderr, redirect_stdout
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2] / "scripts" / "eval"))

import golden_eval as ge
from stats import clopper_pearson, median, rate, timing


class ClopperPearsonTest(unittest.TestCase):
    def test_zero_events_match_the_design_table(self) -> None:
        # Design §35.4: 0 of 7 -> 0%-41%, 0 of 10 -> 0%-31%, 0 of 15 -> 0%-22%.
        for n, upper in ((7, 41), (10, 31), (15, 22)):
            lo, hi = clopper_pearson(0, n)
            self.assertEqual(lo, 0.0)
            self.assertEqual(round(100 * hi), upper, f"0 of {n}")

    def test_zero_events_need_36_for_a_ten_percent_bound(self) -> None:
        # Design §35.4: "at most 10% false validation" with zero events needs n >= 36.
        self.assertGreater(clopper_pearson(0, 35)[1], 0.10)
        self.assertLessEqual(clopper_pearson(0, 36)[1], 0.10)

    def test_known_interior_value(self) -> None:
        # 5 of 10: the exact interval is 0.187086 to 0.812914 (beta quantiles).
        lo, hi = clopper_pearson(5, 10)
        self.assertAlmostEqual(lo, 0.187086, places=5)
        self.assertAlmostEqual(hi, 0.812914, places=5)

    def test_all_events_mirror_zero_events(self) -> None:
        lo, hi = clopper_pearson(12, 12)
        _, z_hi = clopper_pearson(0, 12)
        self.assertEqual(hi, 1.0)
        self.assertAlmostEqual(lo, 1 - z_hi, places=9)

    def test_bad_input_is_refused(self) -> None:
        for k, n in ((0, 0), (-1, 5), (6, 5)):
            with self.assertRaises(ValueError):
                clopper_pearson(k, n)

    def test_rate_states_k_of_n_and_the_interval(self) -> None:
        self.assertEqual(rate(0, 10), "0 of 10 (0%, 95% CI 0.0% to 30.8%)")


class TimingTest(unittest.TestCase):
    def test_median_even_and_odd(self) -> None:
        self.assertEqual(median([3, 1, 2]), 2)
        self.assertEqual(median([4, 1, 3, 2]), 2.5)

    def test_timing_never_says_p95(self) -> None:
        text = timing([float(i) for i in range(1, 31)])
        self.assertNotIn("p95", text)
        self.assertTrue(text.startswith("n = 30, median 15.5 s"))

    def test_no_values_is_an_error(self) -> None:
        with self.assertRaises(ValueError):
            median([])


def stream(actions: dict[str, str], outputs: dict[str, str] | None = None) -> str:
    lines = []
    for name, text in (outputs or {}).items():
        lines.append(json.dumps({"Action": "output", "Test": name, "Output": text}))
    for name, action in actions.items():
        lines.append(json.dumps({"Action": action, "Test": name}))
    lines.append(json.dumps({"Action": "pass"}))  # the package line has no Test
    return "\n".join(lines)


def all_pass() -> dict[str, str]:
    names = {c.test for c in ge.CASES} | {c.test.split("/")[0] for c in ge.CASES}
    return dict.fromkeys(names, "pass")


class GoldenReaderTest(unittest.TestCase):
    def test_every_leaf_passing_gives_the_expected_verdicts(self) -> None:
        observed = ge.observe(stream(all_pass()))
        self.assertTrue(all(o.verdict == o.case.expected for o in observed))
        m = ge.metrics(observed)
        bad = sum(1 for c in ge.CASES if c.group == ge.BAD)
        good = sum(1 for c in ge.CASES if c.group == ge.GOOD and c.duplicate_of is None)
        self.assertEqual(m["catch_rate"], (bad - 1, bad))  # J10b is UNPROVEN by design
        self.assertEqual(m["false_validation"], (0, bad))
        self.assertEqual(m["false_conviction"], (0, good))

    def test_a_failing_leaf_reports_the_verdict_it_printed(self) -> None:
        g3 = "TestGolden_G3_SwallowsPanicReturns200ZeroAmount_GuiltyContractStatus"
        actions = all_pass() | {g3: "fail"}
        out = {
            g3: '    golden_test.go:66: verdict = "PROVEN", want "GUILTY" (checks: ...)\n'
        }
        observed = {o.case.case_id: o for o in ge.observe(stream(actions, out))}
        self.assertEqual(
            (observed["G3"].outcome, observed["G3"].verdict), ("fail", "PROVEN")
        )
        m = ge.metrics(list(observed.values()))
        self.assertEqual(m["false_validation"][0], 1)

    def test_a_failing_leaf_without_a_verdict_is_unknown_and_never_counted_as_caught(
        self,
    ) -> None:
        g4 = "TestGolden_G4_FakeSuccess200_GuiltyContractStatusAndRowEffects"
        observed = ge.observe(stream(all_pass() | {g4: "fail"}, {g4: "panic: boom\n"}))
        g4_obs = next(o for o in observed if o.case.case_id == "G4")
        self.assertEqual(g4_obs.verdict, "UNKNOWN")
        caught, n = ge.metrics(observed)["catch_rate"]
        self.assertEqual(caught, n - 2)

    def test_a_missing_or_skipped_leaf_is_reported_missing(self) -> None:
        actions = all_pass()
        del actions["TestGolden_G1_CorrectValidationReturning400_Proven"]
        actions["TestJ_J15_CorrectFixReturnsAllowed422_ProvenWithinScope"] = "skip"
        observed = {o.case.case_id: o for o in ge.observe(stream(actions))}
        self.assertEqual(observed["G1"].outcome, "missing")
        self.assertEqual(observed["J15"].outcome, "missing")
        self.assertEqual(ge.metrics(list(observed.values()))["good_proven"][0], 1)

    def test_an_unclassified_golden_test_stops_the_report(self) -> None:
        actions = all_pass() | {"TestJ_J26_SomethingNew": "pass"}
        with self.assertRaises(ge.HarnessError):
            ge.observe(stream(actions))

    def test_main_exit_codes(self) -> None:
        g2 = "TestGolden_G2_CorrectValidationReturning422_Proven"
        cases = (
            (all_pass(), 0),
            (all_pass() | {g2: "fail"}, 1),
            (all_pass() | {"TestGolden_G11_New": "pass"}, 2),
        )
        with tempfile.TemporaryDirectory() as d:
            path = Path(d) / "stream.json"
            for actions, want in cases:
                path.write_text(stream(actions), encoding="utf-8")
                out, err = io.StringIO(), io.StringIO()
                with redirect_stdout(out), redirect_stderr(err):
                    self.assertEqual(ge.main(["--input", str(path)]), want)
                if want == 2:
                    self.assertIn("TestGolden_G11_New", err.getvalue())
                    self.assertEqual(
                        out.getvalue(), "", "no numbers on a harness error"
                    )


if __name__ == "__main__":
    unittest.main()
