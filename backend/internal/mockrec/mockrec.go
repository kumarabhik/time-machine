// Package mockrec is the strict dependency mock and trusted call recorder (design doc §33.12,
// §33.7, roadmap S04). It runs inside the trusted runner container, never inside the guest.
//
// Strict means: a call must match a declared operation, the fixture's parameters and, for
// ordered plans, the next position; a fixture's call budget can't be exceeded; a required
// fixture must be consumed. Anything else is recorded as unexpected and answered with an error.
// There is no fallback to a live service.
package mockrec

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"time"
)

// Version identifies the mock semantics; it goes into the manifest's mock_version.
const Version = "strict-mock-v1"

// UnexpectedStatus answers a call the plan doesn't allow. The app sees a failing dependency.
const UnexpectedStatus = 599

// MaxLatency caps a fixture's simulated latency.
const MaxLatency = 5 * time.Second

// Plan is every mocked dependency for one case (or one sequential scenario).
type Plan struct {
	Dependencies []Dependency `json:"dependencies"`
}

// Dependency is one external service.
type Dependency struct {
	Name string `json:"name"`
	// Operations maps an operation name to "METHOD /path" (from the service registration).
	Operations map[string]string `json:"operations"`
	// Ordered: calls must consume fixtures in list order.
	Ordered  bool      `json:"ordered"`
	Fixtures []Fixture `json:"fixtures"`
}

// Fixture is one allowed call and its recorded response.
type Fixture struct {
	Operation string `json:"operation"`
	// Match lists body parameters that must equal these values; other parameters are recorded
	// but not compared (generated IDs differ between the original and a patched run).
	Match map[string]any `json:"match,omitempty"`
	// Times is how many calls the fixture answers; 0 means any number.
	Times    int      `json:"times"`
	Required bool     `json:"required"`
	Response Response `json:"response"`
}

// Response is the recorded answer.
type Response struct {
	Status    int             `json:"status"`
	Body      json.RawMessage `json:"body,omitempty"`
	LatencyMS int             `json:"latency_ms,omitempty"`
}

// Call is one recorded outbound call.
type Call struct {
	Seq        int             `json:"seq"`
	Dependency string          `json:"dependency"`
	Operation  string          `json:"operation,omitempty"`
	Method     string          `json:"method"`
	Path       string          `json:"path"`
	Params     json.RawMessage `json:"params,omitempty"`
	Fixture    int             `json:"fixture"` // index in the dependency's fixtures; -1 if unexpected
	Status     int             `json:"status"`
	Unexpected bool            `json:"unexpected"`
	Reason     string          `json:"reason,omitempty"`
}

// Unconsumed is a required fixture that no call used.
type Unconsumed struct {
	Dependency string `json:"dependency"`
	Fixture    int    `json:"fixture"`
	Operation  string `json:"operation"`
}

// Recording is what the recorder observed. Counts are keyed "dependency.operation" and include
// unexpected calls to a known operation, so the Judge can compare them with the contract's
// outbound_calls.
type Recording struct {
	MockVersion string         `json:"mock_version"`
	Calls       []Call         `json:"calls"`
	Counts      map[string]int `json:"counts"`
	Unconsumed  []Unconsumed   `json:"unconsumed"`
}

// OK reports a clean strict run: no unexpected call and nothing required left unconsumed.
func (r Recording) OK() bool {
	if len(r.Unconsumed) > 0 {
		return false
	}
	for _, c := range r.Calls {
		if c.Unexpected {
			return false
		}
	}
	return true
}

// Since returns the calls after mark (see Mock.Mark), with counts for those calls only. It is
// used for the last step of a sequential scenario; Unconsumed always covers the whole plan.
func (r Recording) Since(mark int) Recording {
	out := Recording{MockVersion: r.MockVersion, Counts: map[string]int{}, Unconsumed: r.Unconsumed}
	for _, c := range r.Calls {
		if c.Seq > mark {
			out.Calls = append(out.Calls, c)
			if c.Operation != "" {
				out.Counts[c.Dependency+"."+c.Operation]++
			}
		}
	}
	return out
}

// Digest is a stable hash of the plan (map keys are sorted by encoding/json).
func (p Plan) Digest() (string, error) {
	b, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

type opSpec struct{ method, path string }

type depState struct {
	dep   Dependency
	ops   map[string]opSpec
	used  []int
	match []map[string]any // normalized Match per fixture
	next  int              // ordered: first fixture not yet exhausted
}

// Mock serves one plan and records every call. Safe for concurrent use.
type Mock struct {
	mu    sync.Mutex
	deps  map[string]*depState
	order []string
	calls []Call
	sleep func(time.Duration)
}

// New validates plan and returns a mock for it.
func New(plan Plan) (*Mock, error) {
	m := &Mock{deps: map[string]*depState{}, sleep: time.Sleep}
	for _, d := range plan.Dependencies {
		if d.Name == "" || strings.ContainsAny(d.Name, "/ ") {
			return nil, fmt.Errorf("mockrec: invalid dependency name %q", d.Name)
		}
		if _, dup := m.deps[d.Name]; dup {
			return nil, fmt.Errorf("mockrec: dependency %s declared twice", d.Name)
		}
		st := &depState{dep: d, ops: map[string]opSpec{}, used: make([]int, len(d.Fixtures))}
		for op, spec := range d.Operations {
			method, path, ok := strings.Cut(spec, " ")
			if !ok || method == "" || !strings.HasPrefix(path, "/") {
				return nil, fmt.Errorf("mockrec: %s.%s: operation must be \"METHOD /path\", got %q", d.Name, op, spec)
			}
			st.ops[op] = opSpec{strings.ToUpper(method), path}
		}
		for i, f := range d.Fixtures {
			if _, ok := st.ops[f.Operation]; !ok {
				return nil, fmt.Errorf("mockrec: %s fixture %d: undeclared operation %q", d.Name, i, f.Operation)
			}
			if f.Times < 0 {
				return nil, fmt.Errorf("mockrec: %s fixture %d: negative times", d.Name, i)
			}
			if f.Response.Status < 100 || f.Response.Status > 599 {
				return nil, fmt.Errorf("mockrec: %s fixture %d: invalid status %d", d.Name, i, f.Response.Status)
			}
			norm, err := normalize(f.Match)
			if err != nil {
				return nil, fmt.Errorf("mockrec: %s fixture %d: %w", d.Name, i, err)
			}
			st.match = append(st.match, norm)
		}
		m.deps[d.Name] = st
		m.order = append(m.order, d.Name)
	}
	return m, nil
}

// normalize round-trips a value through JSON so fixture values and decoded request bodies use
// the same representation (json.Number for numbers).
func normalize(v map[string]any) (map[string]any, error) {
	if len(v) == 0 {
		return nil, nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	return out, decode(b, &out)
}

func decode(b []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	return dec.Decode(v)
}

// Mark returns the current call count; Recording.Since(mark) returns later calls.
func (m *Mock) Mark() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.calls)
}

// Handle answers one call to dependency and records it.
func (m *Mock) Handle(dependency, method, path string, body []byte) (int, []byte) {
	m.mu.Lock()
	call := Call{Seq: len(m.calls) + 1, Dependency: dependency, Method: method, Path: path, Fixture: -1}
	if len(body) > 0 {
		call.Params = json.RawMessage(append([]byte(nil), body...))
	}
	resp, reason := m.match(&call, body)
	if reason != "" {
		call.Unexpected, call.Reason, call.Status = true, reason, UnexpectedStatus
		m.calls = append(m.calls, call)
		m.mu.Unlock()
		msg, _ := json.Marshal(map[string]string{"error": "strict mock: unexpected call", "reason": reason})
		return UnexpectedStatus, msg
	}
	call.Status = resp.Status
	m.calls = append(m.calls, call)
	sleep := m.sleep
	m.mu.Unlock()
	if resp.LatencyMS > 0 {
		sleep(min(time.Duration(resp.LatencyMS)*time.Millisecond, MaxLatency))
	}
	return resp.Status, resp.Body
}

// match finds the fixture for call; it returns a reason when there is none. Caller holds mu.
func (m *Mock) match(call *Call, body []byte) (Response, string) {
	st, ok := m.deps[call.Dependency]
	if !ok {
		return Response{}, "unknown dependency"
	}
	for op, spec := range st.ops {
		if spec.method == strings.ToUpper(call.Method) && spec.path == call.Path {
			call.Operation = op
		}
	}
	if call.Operation == "" {
		return Response{}, "undeclared operation"
	}
	var params map[string]any
	if len(body) > 0 {
		if err := decode(body, &params); err != nil {
			return Response{}, "body is not a JSON object"
		}
	}
	candidates := make([]int, 0, len(st.dep.Fixtures))
	if st.dep.Ordered {
		for st.next < len(st.dep.Fixtures) && exhausted(st.dep.Fixtures[st.next], st.used[st.next]) {
			st.next++
		}
		if st.next < len(st.dep.Fixtures) {
			candidates = append(candidates, st.next)
		}
	} else {
		for i := range st.dep.Fixtures {
			candidates = append(candidates, i)
		}
	}
	reason := "no fixture left for operation " + call.Operation
	for _, i := range candidates {
		f := st.dep.Fixtures[i]
		if f.Operation != call.Operation {
			if st.dep.Ordered {
				reason = fmt.Sprintf("out of order: expected %s next", f.Operation)
			}
			continue
		}
		if exhausted(f, st.used[i]) {
			continue
		}
		if !matches(st.match[i], params) {
			reason = fmt.Sprintf("parameters do not match fixture %d", i)
			continue
		}
		st.used[i]++
		call.Fixture = i
		return f.Response, ""
	}
	return Response{}, reason
}

func exhausted(f Fixture, used int) bool { return f.Times > 0 && used >= f.Times }

func matches(want, got map[string]any) bool {
	for k, v := range want {
		gv, ok := got[k]
		if !ok || !reflect.DeepEqual(v, gv) {
			return false
		}
	}
	return true
}

// Recording returns everything observed so far.
func (m *Mock) Recording() Recording {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec := Recording{MockVersion: Version, Calls: append([]Call{}, m.calls...), Counts: map[string]int{}, Unconsumed: []Unconsumed{}}
	for _, name := range m.order {
		st := m.deps[name]
		for op := range st.ops {
			rec.Counts[name+"."+op] = 0
		}
		for i, f := range st.dep.Fixtures {
			if f.Required && st.used[i] == 0 {
				rec.Unconsumed = append(rec.Unconsumed, Unconsumed{Dependency: name, Fixture: i, Operation: f.Operation})
			}
		}
	}
	for _, c := range m.calls {
		if c.Operation != "" {
			rec.Counts[c.Dependency+"."+c.Operation]++
		}
	}
	return rec
}
