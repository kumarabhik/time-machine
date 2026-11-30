package sandbox

import (
	"slices"
	"testing"
)

// ERR-056: under BuildKit, `docker build --quiet` hides a failed step's output, so the compiler's
// message never reaches the Judge or the Defense. Every build uses the classic builder, whatever
// the caller's environment says; other commands keep the caller's environment unchanged.
func TestCommandEnv_BuildsAlwaysUseTheClassicBuilder(t *testing.T) {
	cases := []struct {
		name    string
		environ []string
		args    []string
		want    string // the effective DOCKER_BUILDKIT value, "" when unset
	}{
		{"build, unset", []string{"PATH=/bin"}, []string{"build", "-t", "x", "."}, "0"},
		{"build, caller set BuildKit on", []string{"DOCKER_BUILDKIT=1", "PATH=/bin"}, []string{"build", "."}, "0"},
		{"build, caller already classic", []string{"DOCKER_BUILDKIT=0"}, []string{"build", "."}, "0"},
		{"run keeps the caller's value", []string{"DOCKER_BUILDKIT=1"}, []string{"run", "img"}, "1"},
		{"inspect, unset stays unset", []string{"PATH=/bin"}, []string{"image", "inspect", "x"}, ""},
		{"no args", []string{"PATH=/bin"}, nil, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := commandEnv(tc.environ, tc.args)
			if got := lastValue(env, "DOCKER_BUILDKIT"); got != tc.want {
				t.Errorf("DOCKER_BUILDKIT = %q, want %q (env %v)", got, tc.want, env)
			}
			if !slices.Contains(env, "PATH=/bin") && slices.Contains(tc.environ, "PATH=/bin") {
				t.Errorf("the caller's other variables were dropped: %v", env)
			}
			if n := envCount(env, "DOCKER_BUILDKIT"); n > 1 {
				t.Errorf("DOCKER_BUILDKIT appears %d times: %v", n, env)
			}
		})
	}
}

func lastValue(env []string, key string) string {
	v := ""
	for _, kv := range env {
		if len(kv) > len(key) && kv[:len(key)+1] == key+"=" {
			v = kv[len(key)+1:]
		}
	}
	return v
}

func envCount(env []string, key string) int {
	n := 0
	for _, kv := range env {
		if len(kv) > len(key) && kv[:len(key)+1] == key+"=" {
			n++
		}
	}
	return n
}
