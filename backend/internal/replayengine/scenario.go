package replayengine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"timemachine/backend/internal/mockrec"
	"timemachine/backend/internal/replay"
	"timemachine/backend/internal/runnerapi"
	"timemachine/backend/internal/sandbox"
)

// Step is one request in a sequential scenario (design doc §33.11, roadmap M04).
type Step struct {
	ID        string
	Operation string // e.g. "POST /api/payments/{id}/refund"
	// Request's path, header values and body may contain ${var} placeholders saved by earlier
	// steps.
	Request runnerapi.RequestSpec
	// Save extracts variables from this step's JSON response body: name -> JSON pointer.
	Save map[string]string
}

// Scenario is ordered steps sharing one sandbox and one database clone. A single replay is a
// one-step scenario.
type Scenario struct {
	ID    string
	Steps []Step
	// FailingStep is the step the strict signature is taken from; empty means the last step.
	FailingStep   string
	ReplayEnv     map[string]string
	Mocks         *mockrec.Plan
	Investigation string
}

// StepOutcome is what the trusted observers saw for one step.
type StepOutcome struct {
	ID          string
	Request     runnerapi.RequestSpec // with placeholders resolved
	Observation runnerapi.Observation
	Saved       map[string]string
	DB          *DBObservation     // this step's row diff; nil without an inspector
	Mocks       *mockrec.Recording // this step's calls; nil without a mock plan
}

// ScenarioOutcome is the result of one scenario replay.
type ScenarioOutcome struct {
	Image sandbox.Image
	Steps []StepOutcome
	// Incomplete says why the scenario stopped early (a variable could not be saved or resolved).
	// The steps that ran are kept; the Judge treats an incomplete scenario as MISSING evidence.
	Incomplete string
	AppState   sandbox.ContainerState // at the failing step, or at the end if it was not reached
	Signature  replay.Signature       // at the failing step; zero if it was not reached
	Mocks      *mockrec.Recording     // the whole scenario
	Host       sandbox.HostReport
	WarmClone  bool
	Timings    []Phase
	Duration   time.Duration
}

// Last returns the last step that ran (the one contract expectations apply to).
func (o ScenarioOutcome) Last() (StepOutcome, bool) {
	if len(o.Steps) == 0 {
		return StepOutcome{}, false
	}
	return o.Steps[len(o.Steps)-1], true
}

// ErrScenario means the scenario itself is malformed; nothing was started.
var ErrScenario = errors.New("replayengine: invalid scenario")

var varName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)

// validate checks the scenario before any resource exists and returns the failing step index.
func (sc Scenario) validate() (int, error) {
	if len(sc.Steps) == 0 || len(sc.Steps) > 5 {
		return 0, fmt.Errorf("%w: %d steps (1-5 allowed)", ErrScenario, len(sc.Steps))
	}
	failing := len(sc.Steps) - 1
	ids := map[string]bool{}
	for i, st := range sc.Steps {
		if st.ID == "" || ids[st.ID] {
			return 0, fmt.Errorf("%w: step %d has an empty or duplicate id %q", ErrScenario, i, st.ID)
		}
		ids[st.ID] = true
		for name, ptr := range st.Save {
			if !varName.MatchString(name) {
				return 0, fmt.Errorf("%w: step %s: invalid variable name %q", ErrScenario, st.ID, name)
			}
			if ptr != "" && !strings.HasPrefix(ptr, "/") {
				return 0, fmt.Errorf("%w: step %s: %q is not a JSON pointer", ErrScenario, st.ID, ptr)
			}
		}
		if st.ID == sc.FailingStep {
			failing = i
		}
	}
	if sc.FailingStep != "" && !ids[sc.FailingStep] {
		return 0, fmt.Errorf("%w: failing step %q not found", ErrScenario, sc.FailingStep)
	}
	return failing, nil
}

var placeholder = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]{0,63})\}`)

// resolve substitutes ${var}. In the path a value is path-escaped (it can't add segments); in
// the JSON body it is JSON-string-escaped (it can't break out of its string). An unknown
// variable is an error, never an empty string.
func resolve(req runnerapi.RequestSpec, vars map[string]string) (runnerapi.RequestSpec, error) {
	var missing []string
	sub := func(s string, esc func(string) string) string {
		return placeholder.ReplaceAllStringFunc(s, func(m string) string {
			name := placeholder.FindStringSubmatch(m)[1]
			v, ok := vars[name]
			if !ok {
				missing = append(missing, name)
				return m
			}
			return esc(v)
		})
	}
	out := req
	out.Path = sub(req.Path, url.PathEscape)
	if req.Headers != nil {
		out.Headers = maps.Clone(req.Headers)
		for k, v := range out.Headers {
			out.Headers[k] = sub(v, stripControl)
		}
	}
	if len(req.Body) > 0 {
		out.Body = json.RawMessage(sub(string(req.Body), jsonEscape))
	}
	if req.RawBody != nil {
		rb := sub(*req.RawBody, jsonEscape)
		out.RawBody = &rb
	}
	if len(missing) > 0 {
		return out, fmt.Errorf("unresolved variables %v", missing)
	}
	if len(out.Body) > 0 && !json.Valid(out.Body) {
		return out, errors.New("body is not valid JSON after substitution")
	}
	return out, nil
}

func jsonEscape(v string) string {
	b, _ := json.Marshal(v)
	return string(b[1 : len(b)-1])
}

func stripControl(v string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, v)
}

// save extracts variables from the response body. A missing value is an error: later steps
// would otherwise run against the wrong entity.
func save(obs runnerapi.Observation, spec map[string]string) (map[string]string, error) {
	if len(spec) == 0 {
		return nil, nil
	}
	if obs.Transport != "response" {
		return nil, fmt.Errorf("no response to save %d variables from (%s)", len(spec), obs.Transport)
	}
	dec := json.NewDecoder(bytes.NewReader([]byte(obs.Body)))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("response body is not JSON: %w", err)
	}
	out := map[string]string{}
	for name, ptr := range spec {
		v, err := pointer(doc, ptr)
		if err != nil {
			return out, fmt.Errorf("save %s: %w", name, err)
		}
		switch x := v.(type) {
		case string:
			out[name] = x
		case json.Number:
			out[name] = x.String()
		default:
			return out, fmt.Errorf("save %s: %s is not a string or number", name, ptr)
		}
	}
	return out, nil
}

// pointer resolves an RFC 6901 JSON pointer.
func pointer(doc any, ptr string) (any, error) {
	if ptr == "" {
		return doc, nil
	}
	cur := doc
	for _, tok := range strings.Split(ptr[1:], "/") {
		tok = strings.ReplaceAll(strings.ReplaceAll(tok, "~1", "/"), "~0", "~")
		switch node := cur.(type) {
		case map[string]any:
			v, ok := node[tok]
			if !ok {
				return nil, fmt.Errorf("%s: no member %q", ptr, tok)
			}
			cur = v
		case []any:
			i, err := strconv.Atoi(tok)
			if err != nil || i < 0 || i >= len(node) {
				return nil, fmt.Errorf("%s: bad index %q", ptr, tok)
			}
			cur = node[i]
		default:
			return nil, fmt.Errorf("%s: %q is inside a scalar", ptr, tok)
		}
	}
	return cur, nil
}
