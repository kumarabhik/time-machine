package payment

import (
	"errors"
	"math/rand/v2"
	"testing"
)

func TestCalculateInstallment_Examples(t *testing.T) {
	cases := []struct {
		amount, n, inst, first int64
	}{
		{1000, 1, 1000, 1000},
		{1000, 3, 333, 334}, // T08 remainder allocation
		{1000, 4, 250, 250},
		{5, 5, 1, 1},
		{100_000_000, 24, 4_166_666, 4_166_682},
	}
	for _, c := range cases {
		inst, first, err := CalculateInstallment(c.amount, c.n)
		if err != nil || inst != c.inst || first != c.first {
			t.Errorf("CalculateInstallment(%d, %d) = %d, %d, %v; want %d, %d", c.amount, c.n, inst, first, err, c.inst, c.first)
		}
	}
}

func TestCalculateInstallment_RejectsInvalidCounts(t *testing.T) {
	for _, n := range []int64{0, -1, -9223372036854775808, 6} {
		if _, _, err := CalculateInstallment(5, n); !errors.Is(err, ErrInvalidInstallments) {
			t.Errorf("CalculateInstallment(5, %d) err = %v, want ErrInvalidInstallments", n, err)
		}
	}
}

// Property (contract invariant installment_plan_sums_to_amount): for every valid input the plan
// sums to the amount, every installment is positive, and the remainder is smaller than n.
func TestCalculateInstallment_PlanAlwaysSumsToAmount(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 11))
	for range 100_000 {
		amount := rng.Int64N(MaxAmount) + 1
		n := rng.Int64N(min(MaxInstallments, amount)) + 1
		inst, first, err := CalculateInstallment(amount, n)
		if err != nil {
			t.Fatalf("(%d, %d): %v", amount, n, err)
		}
		if first+inst*(n-1) != amount {
			t.Fatalf("(%d, %d): plan sums to %d", amount, n, first+inst*(n-1))
		}
		if inst <= 0 || first < inst || first-inst >= n {
			t.Fatalf("(%d, %d): inst=%d first=%d", amount, n, inst, first)
		}
	}
}
