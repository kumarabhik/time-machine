// Package sandbox builds and runs historical code in isolated Docker sandboxes (design doc §10,
// §32.4, §33.6–§33.8, roadmap S01–S03, S06). It drives the docker CLI, which behaves identically
// on Windows and Linux hosts and keeps the adapter replaceable (§16.1 SandboxProvider).
package sandbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

// ErrInfra marks infrastructure failures (Docker down, disk full): the trial must report
// infra_unavailable and issue no verdict (§32.9).
var ErrInfra = errors.New("sandbox: infrastructure failure")

// Docker runs docker CLI commands.
type Docker struct {
	Bin string // default "docker"
}

func (d Docker) bin() string {
	if d.Bin == "" {
		return "docker"
	}
	return d.Bin
}

// Run executes docker with args and returns stdout. stdin may be nil.
func (d Docker) Run(ctx context.Context, stdin io.Reader, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, d.bin(), args...)
	cmd.Env = commandEnv(os.Environ(), args)
	cmd.Stdin = stdin
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if strings.Contains(msg, "Cannot connect to the Docker daemon") || strings.Contains(msg, "500 Internal Server Error") ||
			strings.Contains(msg, "failed to connect to the docker API") || strings.Contains(msg, "no space left on device") ||
			unavailableImage(msg) {
			return stdout.Bytes(), fmt.Errorf("%w: docker %s: %s", ErrInfra, args[0], msg)
		}
		return stdout.Bytes(), fmt.Errorf("docker %s: %w: %s", args[0], err, msg)
	}
	return stdout.Bytes(), nil
}

// Exists reports whether `docker <kind> inspect name` succeeds (kind: image, network, container).
func (d Docker) Exists(ctx context.Context, kind, name string) bool {
	_, err := d.Run(ctx, nil, kind, "inspect", name)
	return err == nil
}

// unavailableImage reports a docker message saying an image could not be found or pulled. The
// historical image being gone is infrastructure, never the candidate's fault (X04 S08).
func unavailableImage(msg string) bool {
	for _, s := range []string{"pull access denied", "repository does not exist", "manifest unknown"} {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}

// commandEnv is the environment for `docker args...`: the caller's, except that a build always
// uses the classic builder. BuildKit's `build --quiet` prints no output of a failed step, so the
// compiler's message would never reach the Judge or the Defense (ERR-056, A-5, RQ-3).
func commandEnv(environ, args []string) []string {
	if len(args) == 0 || args[0] != "build" {
		return environ
	}
	env := make([]string, 0, len(environ)+1)
	for _, kv := range environ {
		if !strings.HasPrefix(kv, "DOCKER_BUILDKIT=") {
			env = append(env, kv)
		}
	}
	return append(env, "DOCKER_BUILDKIT=0")
}
