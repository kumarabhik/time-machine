package replayengine

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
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
