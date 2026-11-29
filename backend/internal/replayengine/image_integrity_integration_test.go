package replayengine

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"timemachine/backend/internal/sandbox"
)

// S16 (design §33.19, §33.8): "invalid cached image: detected and rejected". An image already
// present under a candidate's tag is trusted only if its labels say it was built from this commit,
// this patch and this recipe. A different image under the same tag (a stale build, a re-tag, a
// foreign image) is removed and the candidate is built again, so nothing unverified ever runs.
func TestACachedImageThatDoesNotMatchItsTagIsRejectedAndRebuilt(t *testing.T) {
	e, reg, shas, _ := g2Engine(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	repo := filepath.Join(e.RepoRoot, filepath.FromSlash(reg.Repository.LocalPath))
	base, err := exec.CommandContext(ctx, "git", "-C", repo, "show", shas["c1"]+":payment/installment.go").Output()
	if err != nil {
		t.Fatal(err)
	}
	overlay := map[string][]byte{"payment/installment.go": fmt.Appendf(base, "\n// S16 probe %d\n", time.Now().UnixNano())}
	spec := sandbox.BuildSpec{
		RepoDir: repo, CommitSHA: shas["c1"], Overlay: overlay,
		Recipe: sandbox.Recipe{BuilderImage: reg.Build.BuilderImage, RuntimeImage: e.RuntimeImg, Flags: reg.Build.Flags, MainPackage: reg.Build.MainPackage, Env: reg.Build.Env},
	}
	tag := sandbox.ImageTag(spec)
	t.Cleanup(func() { _, _ = e.Docker.Run(context.Background(), nil, "rmi", "-f", tag) })

	// A genuine build first, so the warm builder exists and the counterfeit replaces a real image.
	if _, err := e.ensureImage(ctx, spec); err != nil {
		t.Fatalf("first build: %v", err)
	}
	labels := func() string {
		out, err := e.Docker.Run(ctx, nil, "image", "inspect", "--format",
			`{{index .Config.Labels "tm.commit"}}|{{index .Config.Labels "tm.patch"}}|{{index .Config.Labels "tm.recipe"}}`, tag)
		if err != nil {
			t.Fatalf("inspect %s: %v", tag, err)
		}
		return strings.TrimSpace(string(out))
	}
	genuine := labels()
	if !strings.HasPrefix(genuine, spec.CommitSHA+"|") {
		t.Fatalf("genuine labels = %q", genuine)
	}

	// The counterfeit: the same tag, labels of another commit and patch.
	counterfeit := "FROM scratch\nLABEL tm.commit=0000000000000000000000000000000000000000 tm.patch=forged tm.recipe=forged\n"
	if _, err := e.Docker.Run(ctx, strings.NewReader(counterfeit), "build", "-t", tag, "-"); err != nil {
		t.Fatalf("plant counterfeit: %v", err)
	}
	if got := labels(); !strings.Contains(got, "forged") {
		t.Fatalf("counterfeit not planted: %q", got)
	}

	img, err := e.ensureImage(ctx, spec)
	if err != nil {
		t.Fatalf("ensureImage after the counterfeit: %v", err)
	}
	if img.Cached {
		t.Error("the counterfeit image was accepted as a cache hit")
	}
	if got := labels(); got != genuine {
		t.Errorf("labels after the rebuild = %q, want the genuine %q", got, genuine)
	}
}
