package sandbox

import (
	"errors"
	"fmt"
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

// Edge-case audit L2 (A-5, RQ-3): only the compile step exits with buildFailedCode, so a build
// that stops with it is the candidate's fault; every other failure stays what it was.
func TestCandidateCompileFailureIsTellableFromEveryOtherBuildFailure(t *testing.T) {
	df := dockerfile(testSpec().Recipe, "tm-builder:x-y")
	if !strings.Contains(df, `"/bin/sh","-c","\"$@\" || exit 42"`) {
		t.Errorf("the compile step does not exit with 42 on a compile error:\n%s", df)
	}
	cause := errors.New("exit status 1")
	compile := "./installment.go:14:23: cannot use \"x\" (untyped string constant) as int value in variable declaration"
	for name, tc := range map[string]struct {
		msg       string
		wantBuild bool
	}{
		"classic builder":         {"Step 3/6 : RUN ...\n" + compile + "\nThe command '/bin/sh -c \"$@\" || exit 42' returned a non-zero code: 42", true},
		"BuildKit":                {compile + "\nERROR: process \"/bin/sh -c \\\"$@\\\" || exit 42\" did not complete successfully: exit code: 42", true},
		"another step failed":     {"The command '/bin/sh -c x' returned a non-zero code: 1", false},
		"the builder is missing":  {"pull access denied for tm-builder, repository does not exist", false},
		"code 420 is not code 42": {"returned a non-zero code: 420", false},
		"exit status 1 is not 42": {"docker build: exit status 1: pull access denied", false},
		"classic builder, quiet":  {"build tm-app:x: docker build: exit status 42: DEPRECATED: The legacy builder is deprecated.\nSending build context to Docker daemon  4.335MB\n\x1b[91m# paymentservice/payment\n" + compile + "\x1b[0m", true},
		"exit code 142 is not 42": {"did not complete successfully: exit code: 142", false},
	} {
		t.Run(name, func(t *testing.T) {
			err := classifyBuild(fmt.Errorf("docker build: %w: %s", cause, tc.msg), tc.msg)
			var be *BuildError
			if got := errors.As(err, &be); got != tc.wantBuild {
				t.Fatalf("BuildError = %v, want %v (%v)", got, tc.wantBuild, err)
			}
			if tc.wantBuild && (!strings.Contains(be.Output, "installment.go:14:23") || !errors.Is(err, ErrBuild)) {
				t.Errorf("output %q", be.Output)
			}
			if tc.wantBuild {
				for _, noise := range []string{"DEPRECATED", "Sending build context", "\x1b[", "non-zero code", "did not complete"} {
					if strings.Contains(be.Output, noise) {
						t.Errorf("the compiler message keeps Docker's %q: %q", noise, be.Output)
					}
				}
			}
			if !tc.wantBuild && !errors.Is(err, cause) {
				t.Errorf("a non-compile failure lost its cause: %v", err)
			}
		})
	}
}
