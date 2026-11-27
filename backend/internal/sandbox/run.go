package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"timemachine/backend/internal/mockrec"
	"timemachine/backend/internal/runnerapi"
)

// Labels on every sandbox resource. Cleanup targets an exact run ID + generation (§33.10, S06).
const (
	LabelRun        = "tm.run"
	LabelGeneration = "tm.gen"
	LabelRole       = "tm.role"
	// LabelOwner names the Time Machine instance that created a resource; a reaper only ever
	// touches its own (ERR-028).
	LabelOwner = "tm.owner"
)

// Limits are the per-container resource limits (§10.3, S02). They are never relaxed to make
// something work (AGENTS.md Rule 8.4).
type Limits struct {
	Memory string // e.g. 512m (swap is pinned to the same value: no swap)
	CPUs   string // e.g. 1
	PIDs   int    // e.g. 128
}

// DefaultAppLimits and DefaultRunnerLimits follow design §10.3.
var (
	DefaultAppLimits    = Limits{Memory: "512m", CPUs: "1", PIDs: 128}
	DefaultRunnerLimits = Limits{Memory: "128m", CPUs: "0.5", PIDs: 64}
)

// RunSpec describes one isolated run of an app image.
type RunSpec struct {
	RunID         string // lowercase letters, digits, underscore
	Generation    int
	AppImage      string
	RunnerImage   string // tm-runner
	DBContainer   string // the sandbox database server container, joined to the run network as "db"
	DBPort        int    // port inside the network (5432)
	Clone         Clone
	DBEnvVar      string // e.g. DATABASE_URL
	AppPort       int
	ReadinessPath string
	Env           map[string]string // service registration env plus replay env (frozen time, seed)
	AppLimits     Limits
	RunnerLimits  Limits
	ReadyTimeout  time.Duration
	// Owner is the Time Machine instance that owns this run (label tm.owner); "" for tools
	// and tests that clean up after themselves.
	Owner string
	// MockPlan, when set, is loaded into the runner's strict mock before the app starts (S04).
	MockPlan *mockrec.Plan
}

// Sandbox is a started run.
type Sandbox struct {
	spec    RunSpec
	d       Docker
	Network string
	App     string
	Runner  string
}

// ContainerState is the trusted host view of a container (from docker inspect, never the guest).
type ContainerState struct {
	Running   bool
	ExitCode  int
	OOMKilled bool
	Status    string
}

func (s RunSpec) labels(role string) []string {
	l := []string{
		"--label", LabelRun + "=" + s.RunID,
		"--label", LabelGeneration + "=" + strconv.Itoa(s.Generation),
		"--label", LabelRole + "=" + role,
	}
	if s.Owner != "" {
		l = append(l, "--label", LabelOwner+"="+s.Owner)
	}
	return l
}

// hardening is the S02 flag set shared by every guest container.
func hardening(l Limits) []string {
	return []string{
		"--read-only",
		"--tmpfs", "/tmp:rw,noexec,nosuid,size=16m",
		"--memory", l.Memory, "--memory-swap", l.Memory,
		"--cpus", l.CPUs,
		"--pids-limit", strconv.Itoa(l.PIDs),
		"--cap-drop", "ALL",
		"--security-opt", "no-new-privileges",
		"--user", "65534:65534",
		// Log cap: a guest printing in a loop cannot fill the host disk (§10.3).
		"--log-driver", "json-file", "--log-opt", "max-size=1m", "--log-opt", "max-file=1",
	}
}

func validRunID(id string) bool {
	if id == "" || len(id) > 40 {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_') {
			return false
		}
	}
	return true
}

// Start creates the internal network, attaches the database server, starts the runner and the
// app, and waits for the app's readiness endpoint. On any failure everything is cleaned up.
func (d Docker) Start(ctx context.Context, spec RunSpec) (*Sandbox, error) {
	if !validRunID(spec.RunID) {
		return nil, fmt.Errorf("sandbox: invalid run id %q", spec.RunID)
	}
	if spec.AppLimits == (Limits{}) {
		spec.AppLimits = DefaultAppLimits
	}
	if spec.RunnerLimits == (Limits{}) {
		spec.RunnerLimits = DefaultRunnerLimits
	}
	if spec.ReadyTimeout == 0 {
		spec.ReadyTimeout = 30 * time.Second
	}
	if spec.DBPort == 0 {
		spec.DBPort = 5432
	}
	gen := strconv.Itoa(spec.Generation)
	sb := &Sandbox{
		spec:    spec,
		d:       d,
		Network: "tm-net-" + spec.RunID + "-g" + gen,
		App:     "tm-app-" + spec.RunID + "-g" + gen,
		Runner:  "tm-runner-" + spec.RunID + "-g" + gen,
	}
	fail := func(err error) (*Sandbox, error) {
		_ = sb.Cleanup(context.WithoutCancel(ctx))
		return nil, err
	}

	// --internal: no route to the internet or the host (§10.3).
	netArgs := append([]string{"network", "create", "--internal"}, spec.labels("network")...)
	if _, err := d.Run(ctx, nil, append(netArgs, sb.Network)...); err != nil {
		return fail(err)
	}
	if _, err := d.Run(ctx, nil, "network", "connect", "--alias", "db", sb.Network, spec.DBContainer); err != nil {
		return fail(err)
	}

	runnerArgs := []string{"run", "-d", "--name", sb.Runner, "--network", sb.Network, "--network-alias", "runner"}
	runnerArgs = append(runnerArgs, spec.labels("runner")...)
	runnerArgs = append(runnerArgs, hardening(spec.RunnerLimits)...)
	runnerArgs = append(runnerArgs, spec.RunnerImage, "serve", "-listen", ":9000", "-mock-listen", ":9001")

	env := map[string]string{}
	for k, v := range spec.Env {
		env[k] = v
	}
	env[spec.DBEnvVar] = fmt.Sprintf("postgres://%s:%s@db:%d/%s?sslmode=disable",
		spec.Clone.Role, spec.Clone.Password, spec.DBPort, spec.Clone.Database)
	env["PORT"] = strconv.Itoa(spec.AppPort)
	env["TM_INGEST_URL"] = "http://runner:9000/ingest/events"
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	appArgs := []string{"run", "-d", "--name", sb.App, "--network", sb.Network, "--network-alias", "app"}
	appArgs = append(appArgs, spec.labels("app")...)
	appArgs = append(appArgs, hardening(spec.AppLimits)...)
	for _, k := range keys {
		appArgs = append(appArgs, "-e", k+"="+env[k])
	}
	appArgs = append(appArgs, spec.AppImage)

	// The runner and the app start concurrently (S08b): neither needs the other to boot. The app
	// sends no request before readiness, and readiness is checked only after the mock plan is
	// loaded, so no request can reach the mock before its plan. A dependency call made during
	// the app's own startup arrives before the plan and is recorded as unexpected (fail closed).
	var wg sync.WaitGroup
	var runnerErr, appErr error
	wg.Add(2)
	go func() { defer wg.Done(); _, runnerErr = d.Run(ctx, nil, runnerArgs...) }()
	go func() { defer wg.Done(); _, appErr = d.Run(ctx, nil, appArgs...) }()
	wg.Wait()
	if err := errors.Join(runnerErr, appErr); err != nil {
		return fail(err)
	}
	if spec.MockPlan != nil {
		if err := sb.loadMockPlan(ctx, *spec.MockPlan); err != nil {
			return fail(err)
		}
	}

	readyURL := fmt.Sprintf("http://app:%d%s", spec.AppPort, spec.ReadinessPath)
	if _, err := d.Run(ctx, nil, "exec", sb.Runner, "/usr/local/bin/runner", "wait-ready",
		"-url", readyURL, "-timeout", spec.ReadyTimeout.String()); err != nil {
		logs, _ := d.Run(context.WithoutCancel(ctx), nil, "logs", "--tail", "20", sb.App)
		return fail(fmt.Errorf("app not ready: %w (app log tail: %s)", err, strings.TrimSpace(string(logs))))
	}
	return sb, nil
}

// Request sends one request through the trusted runner.
func (sb *Sandbox) Request(ctx context.Context, req runnerapi.RequestSpec) (runnerapi.Observation, error) {
	if req.BaseURL == "" {
		req.BaseURL = fmt.Sprintf("http://app:%d", sb.spec.AppPort)
	}
	in, err := json.Marshal(req)
	if err != nil {
		return runnerapi.Observation{}, err
	}
	out, err := sb.d.Run(ctx, bytes.NewReader(in), "exec", "-i", sb.Runner, "/usr/local/bin/runner", "request")
	if err != nil {
		return runnerapi.Observation{}, fmt.Errorf("runner request: %w", err)
	}
	var obs runnerapi.Observation
	if err := json.Unmarshal(out, &obs); err != nil {
		return runnerapi.Observation{}, fmt.Errorf("runner output: %w", err)
	}
	return obs, nil
}

// RequestWithMocks sends one request and reads the strict mock's recording right after it, in a
// single docker exec (S09 timing). Use it when the run has a mock plan.
func (sb *Sandbox) RequestWithMocks(ctx context.Context, req runnerapi.RequestSpec) (runnerapi.Observation, mockrec.Recording, error) {
	if req.BaseURL == "" {
		req.BaseURL = fmt.Sprintf("http://app:%d", sb.spec.AppPort)
	}
	in, err := json.Marshal(req)
	if err != nil {
		return runnerapi.Observation{}, mockrec.Recording{}, err
	}
	out, err := sb.d.Run(ctx, bytes.NewReader(in), "exec", "-i", sb.Runner, "/usr/local/bin/runner", "request-mock")
	if err != nil {
		return runnerapi.Observation{}, mockrec.Recording{}, fmt.Errorf("runner request: %w", err)
	}
	var or runnerapi.ObservedRequest
	if err := json.Unmarshal(out, &or); err != nil {
		return runnerapi.Observation{}, mockrec.Recording{}, fmt.Errorf("runner output: %w", err)
	}
	if or.Recording == nil {
		return runnerapi.Observation{}, mockrec.Recording{}, errors.New("runner output: no mock recording")
	}
	return or.Observation, *or.Recording, nil
}

// AppState inspects the app container from the host.
func (sb *Sandbox) AppState(ctx context.Context) (ContainerState, error) {
	out, err := sb.d.Run(ctx, nil, "inspect", "--format", "{{json .State}}", sb.App)
	if err != nil {
		return ContainerState{}, err
	}
	var st struct {
		Running   bool
		ExitCode  int
		OOMKilled bool
		Status    string
	}
	if err := json.Unmarshal(out, &st); err != nil {
		return ContainerState{}, fmt.Errorf("inspect state: %w", err)
	}
	return ContainerState(st), nil
}

// Cleanup removes this run's containers and network (idempotent). The database clone is dropped
// separately by its Cloner.
func (sb *Sandbox) Cleanup(ctx context.Context) error {
	return sb.d.CleanupRun(ctx, sb.spec.RunID, sb.spec.Generation, sb.spec.DBContainer)
}

// CleanupRun removes every container and network carrying exactly this run ID and generation.
// It never touches resources of another run or another generation of the same run (S06).
func (d Docker) CleanupRun(ctx context.Context, runID string, generation int, dbContainer string) error {
	filters := []string{"--filter", "label=" + LabelRun + "=" + runID, "--filter", "label=" + LabelGeneration + "=" + strconv.Itoa(generation)}
	out, err := d.Run(ctx, nil, append([]string{"ps", "-aq"}, filters...)...)
	if err != nil {
		return err
	}
	var errs []string
	if ids := strings.Fields(string(out)); len(ids) > 0 {
		if _, err := d.Run(ctx, nil, append([]string{"rm", "-f", "-v"}, ids...)...); err != nil {
			errs = append(errs, err.Error())
		}
	}
	out, err = d.Run(ctx, nil, append([]string{"network", "ls", "-q"}, filters...)...)
	if err != nil {
		return err
	}
	for _, id := range strings.Fields(string(out)) {
		if dbContainer != "" {
			_, _ = d.Run(ctx, nil, "network", "disconnect", "-f", id, dbContainer)
		}
		if _, err := d.Run(ctx, nil, "network", "rm", id); err != nil {
			errs = append(errs, err.Error())
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("cleanup %s/g%d: %s", runID, generation, strings.Join(errs, "; "))
	}
	return nil
}
