package judge

import (
	"math"
	"strconv"
)

// RepeatConfidence is the confidence the repeat policy is stated at (design §35.3).
const RepeatConfidence = 0.95

// RepeatStatement is the sentence the certificate, the verdict details and the README carry
// (design §35.3, DEC-039). The rate is 1 - 0.05^(1/3) = 0.6316, rounded up so the claim holds:
// 0.63 itself is detected only 94.9% of the time (DEC-055).
const RepeatStatement = "3 repeats detect a failure that happens in at least 63.2% of runs, at 95% confidence. Rarer flakes can be missed."

// RepeatPolicy is verdict.schema.json#/$defs/RepeatPolicy: what the repeats of every case can
// detect, and the seed of repeat 3's case order (§35.2 rule 3).
type RepeatPolicy struct {
	Repeats                   int     `json:"repeats"`
	DetectsFailureRateAtLeast float64 `json:"detects_failure_rate_at_least"`
	Confidence                float64 `json:"confidence"`
	IndependenceAssumed       bool    `json:"independence_assumed"`
	CaseOrder                 string  `json:"case_order"`
	ShuffleSeed               string  `json:"shuffle_seed,omitempty"`
	Statement                 string  `json:"statement"`
}

// RepeatPolicyOf states the v1 repeat policy. A nil seed means the case runner did not report
// one, and the policy names none rather than inventing it. The seed is a decimal string: a
// uint64 does not survive a JSON reader that decodes numbers as float64.
func RepeatPolicyOf(seed *uint64) RepeatPolicy {
	p := RepeatPolicy{
		Repeats:                   RepeatsPerCase,
		DetectsFailureRateAtLeast: detectableRate(RepeatsPerCase, RepeatConfidence),
		Confidence:                RepeatConfidence,
		IndependenceAssumed:       true,
		CaseOrder:                 "rotated per repeat",
		Statement:                 RepeatStatement,
	}
	if seed != nil {
		p.ShuffleSeed = strconv.FormatUint(*seed, 10)
	}
	return p
}

// detectableRate is the smallest per-run failure rate that n independent repeats catch at least
// once with the given confidence, rounded up to 3 decimals so the stated rate is always caught.
func detectableRate(n int, confidence float64) float64 {
	exact := 1 - math.Pow(1-confidence, 1/float64(n))
	return math.Ceil(exact*1000) / 1000
}
