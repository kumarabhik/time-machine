package sandbox

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// HostReport is what the host monitor measured about the app container from outside it
// (design doc §33.7, roadmap R03). The warden's usage.json is never part of it.
type HostReport struct {
	Running      bool   `json:"running"`
	OOMKilled    bool   `json:"oom_killed"`
	ExitCode     int    `json:"exit_code"`
	RestartCount int    `json:"restart_count"`
	Status       string `json:"status"`

	// Peaks of the samples `docker stats` streamed while the request ran (about one per second),
	// so a very short spike between samples can be missed. Samples says how many there were.
	Samples         int     `json:"samples"`
	MemoryPeakBytes int64   `json:"memory_peak_bytes"`
	MemoryLimit     int64   `json:"memory_limit_bytes"`
	PIDsPeak        int     `json:"pids_peak"`
	CPUPercentPeak  float64 `json:"cpu_percent_peak"`

	// LogBytes is the size of the app's stdout+stderr as Docker kept it (capped by the 1 MB
	// json-file log limit, so LogCapped means the app wrote at least that much).
	LogBytes  int64 `json:"log_bytes"`
	LogCapped bool  `json:"log_capped"`
}

// statsSample is one line of `docker stats --format '{{json .}}'`.
type statsSample struct {
	CPUPerc  string
	MemUsage string
	PIDs     string
}

var ansi = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)

// parseStatsLine reads one streamed stats line (Docker prints terminal escapes between frames).
func parseStatsLine(line string) (mem, limit int64, pids int, cpu float64, ok bool) {
	line = strings.TrimSpace(ansi.ReplaceAllString(line, ""))
	if line == "" {
		return 0, 0, 0, 0, false
	}
	var s statsSample
	if err := json.Unmarshal([]byte(line), &s); err != nil {
		return 0, 0, 0, 0, false
	}
	used, lim, found := strings.Cut(s.MemUsage, "/")
	if !found {
		return 0, 0, 0, 0, false
	}
	var err1, err2, err3, err4 error
	mem, err1 = parseBytes(used)
	limit, err2 = parseBytes(lim)
	pids, err3 = strconv.Atoi(strings.TrimSpace(s.PIDs))
	cpu, err4 = strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(s.CPUPerc), "%"), 64)
	if err := errors.Join(err1, err2, err3, err4); err != nil {
		return 0, 0, 0, 0, false
	}
	return mem, limit, pids, cpu, true
}

var byteUnits = map[string]float64{
	"B": 1, "KB": 1e3, "MB": 1e6, "GB": 1e9, "TB": 1e12,
	"KIB": 1 << 10, "MIB": 1 << 20, "GIB": 1 << 30, "TIB": 1 << 40,
}

// parseBytes reads Docker's human sizes: "53.58MiB", "1.5kB", "0B".
func parseBytes(s string) (int64, error) {
	s = strings.TrimSpace(s)
	i := strings.IndexFunc(s, func(r rune) bool { return (r < '0' || r > '9') && r != '.' })
	if i <= 0 {
		return 0, fmt.Errorf("size %q", s)
	}
	n, err := strconv.ParseFloat(s[:i], 64)
	if err != nil {
		return 0, fmt.Errorf("size %q: %w", s, err)
	}
	unit, ok := byteUnits[strings.ToUpper(s[i:])]
	if !ok {
		return 0, fmt.Errorf("size %q: unknown unit", s)
	}
	return int64(n * unit), nil
}

// Sampler streams `docker stats` for one container until Stop.
type Sampler struct {
	cancel context.CancelFunc
	done   chan struct{}
	mu     sync.Mutex
	rep    HostReport
	err    error
}

// StartMonitor begins sampling container. Call Stop to end it and get the report.
func (d Docker) StartMonitor(ctx context.Context, container string) (*Sampler, error) {
	sctx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(sctx, d.bin(), "stats", "--format", "{{json .}}", container)
	out, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, fmt.Errorf("%w: docker stats: %v", ErrInfra, err)
	}
	s := &Sampler{cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(s.done)
		s.consume(out)
		_ = cmd.Wait() // killed by Stop; its exit status says nothing about the app
	}()
	return s, nil
}

func (s *Sampler) consume(r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		mem, limit, pids, cpu, ok := parseStatsLine(sc.Text())
		if !ok {
			continue
		}
		s.mu.Lock()
		s.rep.Samples++
		s.rep.MemoryPeakBytes = max(s.rep.MemoryPeakBytes, mem)
		s.rep.MemoryLimit = max(s.rep.MemoryLimit, limit)
		s.rep.PIDsPeak = max(s.rep.PIDsPeak, pids)
		s.rep.CPUPercentPeak = max(s.rep.CPUPercentPeak, cpu)
		s.mu.Unlock()
	}
	if err := sc.Err(); err != nil {
		s.mu.Lock()
		s.err = err
		s.mu.Unlock()
	}
}

// firstSampleWait bounds how long Stop waits for docker stats' first frame (it takes about a
// second to appear), so a fast request still gets at least one measurement.
const firstSampleWait = 3 * time.Second

// Stop ends sampling and returns the peaks seen. Samples == 0 means nothing was measured; the
// Judge treats resource checks as MISSING then.
func (s *Sampler) Stop() (HostReport, error) {
	deadline := time.Now().Add(firstSampleWait)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		n := s.rep.Samples
		s.mu.Unlock()
		if n > 0 {
			break
		}
		select {
		case <-s.done:
			deadline = time.Now()
		case <-time.After(50 * time.Millisecond):
		}
	}
	s.cancel()
	select {
	case <-s.done:
	case <-time.After(5 * time.Second):
		return HostReport{}, fmt.Errorf("%w: docker stats did not stop", ErrInfra)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rep, s.err
}

// HostReport finishes a report: container state from `docker inspect` and log size from
// `docker logs`, both read through the Docker daemon, never from inside the guest.
func (sb *Sandbox) HostReport(ctx context.Context, sampled HostReport) (HostReport, error) {
	rep := sampled
	out, err := sb.d.Run(ctx, nil, "inspect", "--format", "{{json .State}}|{{.RestartCount}}", sb.App)
	if err != nil {
		return rep, err
	}
	state, restarts, _ := strings.Cut(strings.TrimSpace(string(out)), "|")
	var st struct {
		Running   bool
		ExitCode  int
		OOMKilled bool
		Status    string
	}
	if err := json.Unmarshal([]byte(state), &st); err != nil {
		return rep, fmt.Errorf("inspect state: %w", err)
	}
	rep.Running, rep.ExitCode, rep.OOMKilled, rep.Status = st.Running, st.ExitCode, st.OOMKilled, st.Status
	if rep.RestartCount, err = strconv.Atoi(restarts); err != nil {
		return rep, fmt.Errorf("inspect restart count %q: %w", restarts, err)
	}

	cmd := exec.CommandContext(ctx, sb.d.bin(), "logs", sb.App)
	counter := &countingWriter{}
	cmd.Stdout, cmd.Stderr = counter, counter
	if err := cmd.Run(); err != nil {
		return rep, fmt.Errorf("docker logs: %w", err)
	}
	rep.LogBytes = counter.n
	rep.LogCapped = counter.n >= logCapBytes/2
	return rep, nil
}

// logCapBytes matches the json-file max-size in hardening(). Docker keeps each line with JSON
// framing, so a log that hit the cap reads back well under 1 MiB (785,149 bytes measured for a
// 32 MiB flood of 1 KB lines, RES-086), and shorter lines lose more to framing. LogCapped is
// therefore a best-effort display flag: true means the app wrote at least about half the cap,
// not proof that lines were dropped. Nothing in the verdict reads it.
const logCapBytes = 1 << 20

type countingWriter struct{ n int64 }

func (w *countingWriter) Write(p []byte) (int, error) {
	w.n += int64(len(p))
	return len(p), nil
}
