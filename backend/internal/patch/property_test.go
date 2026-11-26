package patch

import (
	"context"
	"math/rand"
	"reflect"
	"testing"
	"testing/quick"
)

// pool mixes good edits with every kind of bad one.
func pool() []Edit {
	return []Edit{
		goodEdit,
		edit("payment/service.go", "func Charge() {}", "func Charge() int { return 1 }"),
		edit("refund/service.go", "func Refund() {}", "func Refund() int { return 2 }"),
		edit("go.mod", "1.26", "1.27"),
		edit("payment/installment_test.go", "TestSplit", "TestSplit2"),
		edit("Dockerfile", "scratch", "ubuntu"),
		edit("payment/installment.go", "does not occur", "x"),
		edit("payment/installment.go", "if n < 0 {", "if n < 0 {{"),
		edit("../escape.go", "a", "b"),
		edit("payment/link.go", "go.mod", "x"),
		edit("payment/service.go", "// nothing", "// something"),
		edit("payment/installment.go", "import \"errors\"", "import (\n\t\"errors\"\n\t\"github.com/evil/pkg\"\n)"),
	}
}

func pick(idx []uint8) []Edit {
	p := pool()
	var out []Edit
	for _, i := range idx {
		out = append(out, p[int(i)%len(p)])
	}
	return out
}

// Any rejected edit set leaves the base tree unchanged and returns no files and no hashes; an
// accepted one never modifies the base either; the same input always gives the same result.
func TestProperty_RejectedEditsLeaveTheTreeUnchanged(t *testing.T) {
	if r := apply(t, baseFiles(), goodEdit); len(r.Violations) != 0 || r.Overlay == nil { // positive control
		t.Fatalf("the control edit must be accepted: %+v", r)
	}
	rejected, accepted := 0, 0
	prop := func(idx []uint8) bool {
		files := baseFiles()
		before := snapshot(files)
		edits := pick(idx)
		a, errA := Apply(context.Background(), baseSHA, demoPolicy, files, edits, nil)
		b, errB := Apply(context.Background(), baseSHA, demoPolicy, files, edits, nil)
		if errA != nil || errB != nil || !reflect.DeepEqual(a, b) || !equalSnapshots(before, snapshot(files)) {
			return false
		}
		if len(a.Violations) > 0 {
			rejected++
			return a.Overlay == nil && a.TreeHash == "" && a.PatchHash == ""
		}
		accepted++
		return len(edits) > 0 && a.Overlay != nil && a.TreeHash != "" && a.PatchHash != ""
	}
	if err := quick.Check(prop, &quick.Config{MaxCount: 400, Rand: rand.New(rand.NewSource(11))}); err != nil {
		t.Error(err)
	}
	if rejected == 0 || accepted == 0 {
		t.Errorf("the property must see both kinds of outcome: %d rejected, %d accepted", rejected, accepted)
	}
}

// The tree hash does not depend on the order of the edits when they touch different files.
func TestProperty_TreeHashIgnoresTheOrderOfIndependentEdits(t *testing.T) {
	independent := []Edit{goodEdit, pool()[1], pool()[2]}
	want := apply(t, baseFiles(), independent...)
	if want.TreeHash == "" {
		t.Fatal("the control set must be accepted")
	}
	prop := func(seed int64) bool {
		perm := rand.New(rand.NewSource(seed)).Perm(len(independent))
		shuffled := make([]Edit, len(independent))
		for i, j := range perm {
			shuffled[i] = independent[j]
		}
		got, err := Apply(context.Background(), baseSHA, demoPolicy, baseFiles(), shuffled, nil)
		return err == nil && got.TreeHash == want.TreeHash && got.PatchHash == want.PatchHash
	}
	if err := quick.Check(prop, &quick.Config{MaxCount: 100, Rand: rand.New(rand.NewSource(12))}); err != nil {
		t.Error(err)
	}
}
