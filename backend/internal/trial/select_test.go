package trial

// DEC-043 (design §35.7): the 8-case cap keeps both branches. Alternate between the invalid and
// the valid branch; within a branch rotate across its rules, in received order; store what is
// not picked as `over_cap`; the selection is part of the frozen-set hash.

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"timemachine/backend/internal/judge"
)

func pid(n int) string { return fmt.Sprintf("P%d", n) }

func invalidCurrency(id string) obj {
	return pcase(id, "invalid_currency", payment("cus_a", 1000, "GBP", 2), expectOf([]int{400, 422}, "INVALID_CURRENCY", rowsUntouched, 0))
}

// sevenInvalidThenThreeValid: rules arrive in the order installments (P1-P3), amount (P4, P5),
// malformed (P6), currency (P7); then three valid cases P8 to P10.
func sevenInvalidThenThreeValid() []obj {
	return []obj{
		invalidInstallments("P1", -1), invalidInstallments("P2", -2), invalidInstallments("P3", -3),
		invalidAmount("P4", 0), invalidAmount("P5", -5),
		malformed("P6"),
		invalidCurrency("P7"),
		validCase("P8", 5001, 3), validCase("P9", 5002, 3), validCase("P10", 5003, 3),
	}
}

func idsOf(cs []judge.Case) []string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.CaseID
	}
	return out
}

func rejectedIDs(v Validated, reason string) []string {
	var out []string
	for _, c := range v.Cases {
		if !c.Accepted && c.RejectReason == reason {
			out = append(out, c.CaseID)
		}
	}
	return out
}

// The example of design §35.7: first-8 would keep 1 valid case and the verdict would be UNPROVEN.
func TestSelect_SevenInvalidThenThreeValidKeepsThreeValidAndFiveInvalid(t *testing.T) {
	v := validate(t, sevenInvalidThenThreeValid()...)
	want := judge.Adequacy{Accepted: 8, Valid: 3, Invalid: 5, Varied: 8, Rejected: 2}
	if v.Adequacy != want {
		t.Fatalf("adequacy = %+v, want %+v", v.Adequacy, want)
	}
	if judge.AdequacyState(v.Adequacy) != judge.Pass {
		t.Error("3 valid and 5 invalid is adequate")
	}
	// alternate, invalid first; the invalid branch rotates installments, amount, malformed,
	// currency, then installments again (P2); P5 and P3 do not fit
	if got, want := idsOf(v.Accepted()), []string{"P1", "P2", "P4", "P6", "P7", "P8", "P9", "P10"}; !slices.Equal(got, want) {
		t.Errorf("kept %v, want %v (in received order)", got, want)
	}
	if got := rejectedIDs(v, "over_cap"); !slices.Equal(got, []string{"P3", "P5"}) {
		t.Errorf("over_cap = %v, want [P3 P5]", got)
	}
	for _, c := range v.Cases {
		if c.CaseID == "P3" || c.CaseID == "P5" {
			if c.Accepted || c.RejectReason != "over_cap" {
				t.Errorf("%s: want rejected with the reason over_cap, got %+v", c.CaseID, c)
			}
		}
	}
	if len(v.Cases) != 10 {
		t.Errorf("%d verdicts, want one per case, in received order", len(v.Cases))
	}
	for i, c := range v.Cases {
		if c.CaseID != pid(i+1) {
			t.Errorf("verdict %d is %s: verdicts must stay in received order", i, c.CaseID)
		}
	}
	t.Run("the rule that first-8 would have used gives the verdict UNPROVEN", func(t *testing.T) {
		firstEight := judge.Adequacy{Accepted: 8, Valid: 1, Invalid: 7, Varied: 8, Rejected: 2}
		if judge.AdequacyState(firstEight) != judge.Missing {
			t.Error("control: 1 valid case is not adequate")
		}
	})
}

func TestSelect_AlternatesStartingWithTheInvalidBranch(t *testing.T) {
	var cases []obj
	for i := 1; i <= 10; i++ { // ten invalid, then ten valid
		cases = append(cases, invalidInstallments(pid(i), -i))
	}
	for i := 11; i <= 20; i++ {
		cases = append(cases, validCase(pid(i), 5000+i, 3))
	}
	v := validate(t, cases...)
	if got, want := idsOf(v.Accepted()), []string{"P1", "P2", "P3", "P4", "P11", "P12", "P13", "P14"}; !slices.Equal(got, want) {
		t.Errorf("kept %v, want 4 invalid and 4 valid, the first of each", got)
	}
	if v.Adequacy.Invalid != 4 || v.Adequacy.Valid != 4 || v.Adequacy.Rejected != 12 {
		t.Errorf("adequacy = %+v", v.Adequacy)
	}
}

func TestSelect_WhenOneBranchRunsOutTheOtherKeepsGoing(t *testing.T) {
	cases := []obj{invalidInstallments("P1", -1), invalidAmount("P2", 0)}
	for i := 3; i <= 11; i++ {
		cases = append(cases, validCase(pid(i), 6000+i, 3))
	}
	v := validate(t, cases...)
	if v.Adequacy.Accepted != 8 || v.Adequacy.Invalid != 2 || v.Adequacy.Valid != 6 {
		t.Errorf("adequacy = %+v, want 2 invalid and 6 valid (8 in all)", v.Adequacy)
	}
	if got := rejectedIDs(v, "over_cap"); !slices.Equal(got, []string{"P9", "P10", "P11"}) {
		t.Errorf("over_cap = %v", got)
	}
	// nothing can add an invalid case that was never there: the verdict stays inadequate
	if judge.AdequacyState(v.Adequacy) != judge.Missing {
		t.Error("2 invalid cases are below the 3-per-branch rule")
	}
}

func TestSelect_RotatesAcrossRulesWithinABranch(t *testing.T) {
	// six invalid cases of one rule arrive first, then one each of two other rules; with 8 slots
	// and no valid case, the rotation takes one of each rule before a second of the first.
	cases := []obj{
		invalidInstallments("P1", -1), invalidInstallments("P2", -2), invalidInstallments("P3", -3),
		invalidInstallments("P4", -4), invalidInstallments("P5", -5), invalidInstallments("P6", -6),
		invalidAmount("P7", 0), invalidCurrency("P8"), invalidAmount("P9", -9),
	}
	v := validate(t, cases...)
	// rules by first appearance: installments (P1..P6), amount (P7, P9), currency (P8);
	// rotation: P1, P7, P8, P2, P9, P3, P4, P5 ... so P6 is the one left out
	if got := rejectedIDs(v, "over_cap"); !slices.Equal(got, []string{"P6"}) {
		t.Errorf("over_cap = %v, want [P6]", got)
	}
	if v.Adequacy.Accepted != 8 {
		t.Errorf("adequacy = %+v", v.Adequacy)
	}
}

func TestSelect_NineOrMoreOfOneBranchKeepsTheReceivedOrderOfOneRule(t *testing.T) {
	var cases []obj
	for i := 1; i <= 11; i++ {
		cases = append(cases, validCase(pid(i), 7000+i, 3))
	}
	v := validate(t, cases...)
	if got, want := idsOf(v.Accepted()), []string{"P1", "P2", "P3", "P4", "P5", "P6", "P7", "P8"}; !slices.Equal(got, want) {
		t.Errorf("kept %v, want the first eight of the only rule", got)
	}
	if got := rejectedIDs(v, "over_cap"); !slices.Equal(got, []string{"P9", "P10", "P11"}) {
		t.Errorf("over_cap = %v", got)
	}
}

func TestSelect_EightOrFewerAreAllKept(t *testing.T) {
	v := validate(t, goodSet()...)
	if len(rejectedIDs(v, "over_cap")) != 0 || v.Adequacy.Accepted != 6 {
		t.Errorf("six good cases must all be kept: %+v", v.Adequacy)
	}
	eight := append(goodSet(), validCase("P7", 8001, 3), invalidInstallments("P8", -8))
	if v := validate(t, eight...); v.Adequacy.Accepted != 8 || len(rejectedIDs(v, "over_cap")) != 0 {
		t.Errorf("exactly eight must all be kept: %+v", v.Adequacy)
	}
}

func TestSelect_ACaseRejectedForAnotherReasonNeverTakesASlot(t *testing.T) {
	bad := func(id string) obj { c := validCase(id, 5000, 3); c["contract_rule"] = "no_such_rule"; return c }
	cases := []obj{bad("P1"), bad("P2"), bad("P3")}
	for i := 4; i <= 7; i++ {
		cases = append(cases, invalidInstallments(pid(i), -i))
	}
	for i := 8; i <= 11; i++ {
		cases = append(cases, validCase(pid(i), 9000+i, 3))
	}
	v := validate(t, cases...)
	if v.Adequacy.Accepted != 8 || v.Adequacy.Invalid != 4 || v.Adequacy.Valid != 4 || v.Adequacy.Rejected != 3 {
		t.Errorf("adequacy = %+v: the three bad cases are rejected for their own reason and all eight good ones fit", v.Adequacy)
	}
	if n := len(rejectedIDs(v, "over_cap")); n != 0 {
		t.Errorf("%d cases were called over_cap, but none was over the cap", n)
	}
	for _, c := range v.Cases[:3] {
		if !strings.Contains(c.RejectReason, "no_such_rule") {
			t.Errorf("%s: reason = %q", c.CaseID, c.RejectReason)
		}
	}
}

func TestSelect_IsDeterministic(t *testing.T) {
	a := validate(t, sevenInvalidThenThreeValid()...)
	for i := 0; i < 5; i++ {
		b := validate(t, sevenInvalidThenThreeValid()...)
		if !reflect.DeepEqual(a.Adequacy, b.Adequacy) || !slices.Equal(idsOf(a.Accepted()), idsOf(b.Accepted())) {
			t.Fatalf("run %d chose differently", i)
		}
		for j := range a.Cases {
			if a.Cases[j].Accepted != b.Cases[j].Accepted || a.Cases[j].RejectReason != b.Cases[j].RejectReason {
				t.Fatalf("run %d: case %s changed", i, a.Cases[j].CaseID)
			}
		}
	}
}

// ---- the selection is part of the frozen set and its hash ---------------------------------

func TestSelect_FrozenSetStoresOverCapRowsAndTheSelectionIsInTheHash(t *testing.T) {
	pool := seedInvestigations(t)
	ctx := context.Background()
	a, err := Freeze(ctx, pool, "inv_1", validate(t, sevenInvalidThenThreeValid()...))
	if err != nil {
		t.Fatal(err)
	}
	var overCap, rejected int
	if err := pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE reject_reason = 'over_cap'), count(*) FILTER (WHERE status = 'rejected')
		FROM prosecutor_tests WHERE investigation_id = 'inv_1'`).Scan(&overCap, &rejected); err != nil {
		t.Fatal(err)
	}
	if overCap != 2 || rejected != 2 || len(a.Rows) != 10 {
		t.Errorf("over_cap = %d, rejected = %d, rows = %d; want 2, 2, 10", overCap, rejected, len(a.Rows))
	}

	t.Run("the same cases in the same order give the same hash in another investigation", func(t *testing.T) {
		b, err := Freeze(ctx, pool, "inv_2", validate(t, sevenInvalidThenThreeValid()...))
		if err != nil || b.Hash != a.Hash {
			t.Errorf("hash %s vs %s (%v)", b.Hash, a.Hash, err)
		}
	})

	t.Run("a different selection of the same cases gives a different hash", func(t *testing.T) {
		pool := seedInvestigations(t)
		reordered := sevenInvalidThenThreeValid()
		slices.Reverse(reordered[:7]) // the invalid cases arrive in the opposite order
		v := validate(t, reordered...)
		if got := rejectedIDs(v, "over_cap"); slices.Equal(got, []string{"P3", "P5"}) {
			t.Fatalf("control: the reordered batch must select differently, got %v", got)
		}
		b, err := Freeze(ctx, pool, "inv_1", v)
		if err != nil {
			t.Fatal(err)
		}
		if b.Hash == a.Hash {
			t.Error("a different selection must change the frozen-set hash")
		}
	})

	t.Run("a stored set rebuilds the same adequacy, over_cap included", func(t *testing.T) {
		loaded, ok, err := LoadFrozen(ctx, pool, "inv_1")
		if err != nil || !ok {
			t.Fatal(ok, err)
		}
		v, err := loaded.Validated(contractOf(t, "payments-create.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		if want := (judge.Adequacy{Accepted: 8, Valid: 3, Invalid: 5, Varied: 8, Rejected: 2}); v.Adequacy != want {
			t.Errorf("adequacy = %+v, want %+v", v.Adequacy, want)
		}
		if got := rejectedIDs(v, "over_cap"); !slices.Equal(got, []string{"P3", "P5"}) {
			t.Errorf("over_cap = %v", got)
		}
	})
}
