package sandbox

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestSafeJoinRefusesEscapes(t *testing.T) {
	root := t.TempDir()
	for _, bad := range []string{"../x", "a/../../x", "/etc/passwd", "..", `..\x`} {
		if _, err := safeJoin(root, bad); !errors.Is(err, ErrUnsafePath) {
			t.Errorf("%q: want ErrUnsafePath, got %v", bad, err)
		}
	}
	for _, ok := range []string{"payment/installment.go", "a/../b.go", "./main.go"} {
		p, err := safeJoin(root, ok)
		if err != nil || !strings.HasPrefix(p, root+string(filepath.Separator)) {
			t.Errorf("%q: got %q, %v", ok, p, err)
		}
	}
}

func TestPatchHashIsStableAndOrderIndependent(t *testing.T) {
	a := map[string][]byte{"x.go": []byte("1"), "y.go": []byte("2")}
	b := map[string][]byte{"y.go": []byte("2"), "x.go": []byte("1")}
	if PatchHash(a) != PatchHash(b) {
		t.Fatal("order changed the hash")
	}
	if PatchHash(nil) != "base" {
		t.Fatal("baseline must be 'base'")
	}
	// Moving bytes between name and content must change the hash.
	c := map[string][]byte{"x.go1": []byte(""), "y.go": []byte("2")}
	if PatchHash(a) == PatchHash(c) {
		t.Fatal("ambiguous encoding")
	}
}

func TestImageTagChangesWithEveryInput(t *testing.T) {
	base := BuildSpec{CommitSHA: strings.Repeat("a", 40), Recipe: Recipe{BuilderImage: "golang:1.26-bookworm", RuntimeImage: "tm-runtime", Flags: []string{"-trimpath"}, MainPackage: "."}}
	tags := map[string]bool{ImageTag(base): true}
	variants := []func(*BuildSpec){
		func(s *BuildSpec) { s.CommitSHA = strings.Repeat("b", 40) },
		func(s *BuildSpec) { s.Overlay = map[string][]byte{"p.go": []byte("x")} },
		func(s *BuildSpec) { s.Recipe.Flags = []string{"-trimpath", "-gcflags=all=-l"} },
		func(s *BuildSpec) { s.Recipe.BuilderImage = "golang:1.27" },
	}
	for i, mut := range variants {
		s := base
		mut(&s)
		tag := ImageTag(s)
		if tags[tag] {
			t.Fatalf("variant %d reused tag %s", i, tag)
		}
		tags[tag] = true
	}
}

func TestDockerfileIsTrustedAndHardened(t *testing.T) {
	df := dockerfile(Recipe{BuilderImage: "golang:1.26-bookworm", RuntimeImage: "tm-runtime", Flags: []string{"-mod=vendor"}, MainPackage: "."}, "tm-builder:abc-def")
	for _, want := range []string{"USER 65534:65534", "GOPROXY=off", "/usr/local/bin/warden", `"go","build","-mod=vendor","-o","/out/service","."`} {
		if !strings.Contains(df, want) {
			t.Errorf("dockerfile missing %q:\n%s", want, df)
		}
	}
}

func TestValidRunID(t *testing.T) {
	for _, ok := range []string{"run_1", "abc123"} {
		if !validRunID(ok) {
			t.Errorf("%q should be valid", ok)
		}
	}
	for _, bad := range []string{"", "Run", "a-b", "a;rm", strings.Repeat("a", 41)} {
		if validRunID(bad) {
			t.Errorf("%q should be invalid", bad)
		}
	}
}

func TestHardeningFlags(t *testing.T) {
	got := strings.Join(hardening(DefaultAppLimits), " ")
	for _, want := range []string{"--read-only", "--memory 512m --memory-swap 512m", "--pids-limit 128", "--cap-drop ALL", "--security-opt no-new-privileges", "--user 65534:65534"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
}

func TestHardeningCapsLogs(t *testing.T) {
	got := strings.Join(hardening(DefaultRunnerLimits), " ")
	if !strings.Contains(got, "--log-opt max-size=1m --log-opt max-file=1") {
		t.Fatalf("log cap missing: %s", got)
	}
}

func TestParseCloneName(t *testing.T) {
	ref, ok := parseCloneName("run_g2_ab12_g3")
	if !ok || ref != (RunRef{RunID: "g2_ab12", Generation: 3}) {
		t.Fatalf("got %+v %v", ref, ok)
	}
	for _, bad := range []string{"sandbox", "run_", "run_x", "run_x_gA", "run__g1", "run_X_g1"} {
		if _, ok := parseCloneName(bad); ok {
			t.Errorf("%q should not parse", bad)
		}
	}
}
