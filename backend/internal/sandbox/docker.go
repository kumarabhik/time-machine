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
	cmd.Stdin = stdin
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if strings.Contains(msg, "Cannot connect to the Docker daemon") || strings.Contains(msg, "500 Internal Server Error") ||
			strings.Contains(msg, "failed to connect to the docker API") || strings.Contains(msg, "no space left on device") {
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
