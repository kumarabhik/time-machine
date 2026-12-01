package replayengine

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"timemachine/backend/internal/sandbox"
)

// ERR-045: two slots that open at once for a new candidate must build its image once. The
// second waits for the first and gets the cached image. Needs what g2Engine needs; skipped
// otherwise. One cold build takes about a minute on the demo laptop.
func TestTwoSlotsBuildANewCandidateImageOnce(t *testing.T) {
	e, reg, shas, _ := g2Engine(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	repo := filepath.Join(e.RepoRoot, filepath.FromSlash(reg.Repository.LocalPath))
	base, err := exec.CommandContext(ctx, "git", "-C", repo, "show", shas["c1"]+":payment/installment.go").Output()
	if err != nil {
		t.Fatal(err)
	}
	overlay := map[string][]byte{"payment/installment.go": fmt.Appendf(base, "\n// ERR-045 probe %d\n", time.Now().UnixNano())}
	spec := sandbox.BuildSpec{
		RepoDir: repo, CommitSHA: shas["c1"], Overlay: overlay,
		Recipe: sandbox.Recipe{BuilderImage: reg.Build.BuilderImage, RuntimeImage: e.RuntimeImg, Flags: reg.Build.Flags, MainPackage: reg.Build.MainPackage, Env: reg.Build.Env},
	}
	t.Cleanup(func() { _, _ = e.Docker.Run(context.Background(), nil, "rmi", sandbox.ImageTag(spec)) })

	var wg sync.WaitGroup
	imgs := make([]sandbox.Image, 2)
	errs := make([]error, 2)
	for i := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			imgs[i], errs[i] = e.ensureImage(ctx, spec)
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("slot %d: %v", i+1, err)
		}
	}
	if imgs[0].Tag != imgs[1].Tag {
		t.Fatalf("tags differ: %s, %s", imgs[0].Tag, imgs[1].Tag)
	}
	if imgs[0].Cached == imgs[1].Cached {
		t.Errorf("cached = %v and %v: exactly one slot builds and the other reuses its image", imgs[0].Cached, imgs[1].Cached)
	}
}

// Edge-case audit L2 (design assumption A-5, RQ-3): a candidate that parses but does not compile
// is the patch's fault, never an infrastructure error. The build returns a *sandbox.BuildError
// carrying the compiler's message, so the Judge can rule it GUILTY instead of retrying the job.
func TestACandidateThatDoesNotCompileIsABuildErrorNotInfrastructure(t *testing.T) {
	e, reg, shas, _ := g2Engine(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	repo := filepath.Join(e.RepoRoot, filepath.FromSlash(reg.Repository.LocalPath))
	base, err := exec.CommandContext(ctx, "git", "-C", repo, "show", shas["c1"]+":payment/installment.go").Output()
	if err != nil {
		t.Fatal(err)
	}
	broken := fmt.Appendf(base, "\nvar tmTypeError int = \"not an int\" // L2 probe %d\n", time.Now().UnixNano())
	// The classic builder keeps a failed step's container unless the build says otherwise;
	// a failed compile must leave nothing behind (S06).
	failedSteps := func() int {
		out, err := e.Docker.Run(ctx, nil, "ps", "-aq", "--filter", "exited=42")
		if err != nil {
			t.Fatal(err)
		}
		return len(strings.Fields(string(out)))
	}
	before := failedSteps()
	defer func() {
		if after := failedSteps(); after != before {
			t.Errorf("the failed build left %d stopped containers behind", after-before)
		}
	}()
	spec := sandbox.BuildSpec{
		RepoDir: repo, CommitSHA: shas["c1"], Overlay: map[string][]byte{"payment/installment.go": broken},
		Recipe: sandbox.Recipe{BuilderImage: reg.Build.BuilderImage, RuntimeImage: e.RuntimeImg, Flags: reg.Build.Flags, MainPackage: reg.Build.MainPackage, Env: reg.Build.Env},
	}
	_, err = e.ensureImage(ctx, spec)
	var be *sandbox.BuildError
	switch {
	case err == nil:
		t.Fatal("a candidate with a type error built")
	case errors.Is(err, sandbox.ErrInfra):
		t.Fatalf("a compile error was classified as infrastructure: %v", err)
	case !errors.As(err, &be) || !errors.Is(err, sandbox.ErrBuild):
		t.Fatalf("err = %v, want a *sandbox.BuildError", err)
	}
	if !strings.Contains(be.Output, "installment.go") || !strings.Contains(be.Output, "cannot use") || strings.Contains(be.Output, "Sending build context") {
		t.Errorf("the build error does not carry just the compiler's message: %q", be.Output)
	}
}

// X04 S08 (design §33.19): the historical build image is unavailable. The build is never the
// patch's fault (no *sandbox.BuildError, so the Judge cannot rule GUILTY on it) and is reported as
// infrastructure (sandbox.ErrInfra: no replay, no verdict); no image is left behind.
func TestAnUnavailableHistoricalImageIsInfrastructureNotTheCandidate(t *testing.T) {
	e, reg, shas, _ := g2Engine(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	repo := filepath.Join(e.RepoRoot, filepath.FromSlash(reg.Repository.LocalPath))
	spec := sandbox.BuildSpec{
		RepoDir: repo, CommitSHA: shas["c1"],
		Recipe: sandbox.Recipe{BuilderImage: "tm-unavailable-historical-image:never", RuntimeImage: e.RuntimeImg,
			Flags: reg.Build.Flags, MainPackage: reg.Build.MainPackage, Env: reg.Build.Env},
	}
	img, err := e.ensureImage(ctx, spec)
	var be *sandbox.BuildError
	switch {
	case err == nil:
		t.Fatal("a build from an image that does not exist succeeded")
	case errors.As(err, &be) || errors.Is(err, sandbox.ErrBuild):
		t.Fatalf("an unavailable image was blamed on the candidate: %v", err)
	case !errors.Is(err, sandbox.ErrInfra):
		t.Fatalf("err = %v, want sandbox.ErrInfra", err)
	}
	if img.Tag != "" && e.Docker.Exists(ctx, "image", img.Tag) {
		t.Errorf("an image %s was left behind", img.Tag)
	}
}
