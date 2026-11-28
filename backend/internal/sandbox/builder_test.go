package sandbox

import (
	"strings"
	"testing"
)

// ERR-045: a candidate build starts from a warm builder image whose Go build cache holds the base
// commit's compile, so only the patched packages recompile. The builder is made from trusted
// inputs only: the base commit and the registration's recipe, never a patch.

func testSpec() BuildSpec {
	return BuildSpec{CommitSHA: strings.Repeat("a", 40), Recipe: Recipe{BuilderImage: "golang:1.26-bookworm", RuntimeImage: "tm-runtime", Flags: []string{"-mod=vendor", "-trimpath"}, MainPackage: "."}}
}

func TestBuilderTagNamesTheCommitAndRecipeButNeverThePatch(t *testing.T) {
	base := testSpec()
	tag := BuilderTag(base)
	if !strings.HasPrefix(tag, "tm-builder:") {
		t.Fatalf("builder tag = %q", tag)
	}
	patched := base
	patched.Overlay = map[string][]byte{"payment/installment.go": []byte("package payment")}
	if BuilderTag(patched) != tag {
		t.Error("a patch changed the builder tag: the warm cache must come from the base commit only")
	}
	other := base
	other.CommitSHA = strings.Repeat("b", 40)
	if BuilderTag(other) == tag {
		t.Error("a different commit shares a builder")
	}
	flags := base
	flags.Recipe.Flags = []string{"-mod=vendor"}
	if BuilderTag(flags) == tag {
		t.Error("different build flags share a builder")
	}
}

func TestBuilderDockerfileCompilesTheBaseIntoTheCache(t *testing.T) {
	df := builderDockerfile(testSpec().Recipe)
	for _, want := range []string{"FROM golang:1.26-bookworm", "GOCACHE=/gocache", "GOPROXY=off", "CGO_ENABLED=0", `"go","build","-mod=vendor","-trimpath","-o","/out/service","."`} {
		if !strings.Contains(df, want) {
			t.Errorf("builder dockerfile missing %q:\n%s", want, df)
		}
	}
	if strings.Contains(df, "ENTRYPOINT") || strings.Contains(df, "warden") {
		t.Errorf("the builder is never run as a sandbox:\n%s", df)
	}
}

func TestCandidateDockerfileStartsFromTheWarmBuilder(t *testing.T) {
	r := testSpec().Recipe
	df := dockerfile(r, "tm-builder:aaaaaaaaaaaa-0123456789ab")
	for _, want := range []string{"FROM tm-builder:aaaaaaaaaaaa-0123456789ab AS build", "GOCACHE=/gocache", "FROM tm-runtime", "USER 65534:65534"} {
		if !strings.Contains(df, want) {
			t.Errorf("candidate dockerfile missing %q:\n%s", want, df)
		}
	}
	if strings.Contains(df, "FROM "+r.BuilderImage) {
		t.Errorf("the candidate build must not start from the cold builder image:\n%s", df)
	}
}
