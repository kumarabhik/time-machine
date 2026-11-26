// Package experiment holds the deterministic parts of causal experiments (design doc §33.14,
// §33.16, roadmap J06): applying a hypothesis's request_override to the failing request, and
// deciding from trusted observations whether the experiment supports the hypothesis.
//
// The rule is mechanical, never an agent's opinion: a hypothesis is EXPERIMENTALLY_SUPPORTED
// when changing only what it names makes the original strict signature disappear without
// another crash taking its place. The investigation's causal confidence is set by the Judge.
package experiment

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"timemachine/backend/internal/replay"
	"timemachine/backend/internal/runnerapi"
)

// Override is a hypothesis's machine-runnable experiment (agent-io Experiment.request_override).
//   - Body is an RFC 7396 JSON merge patch applied to the failing request's body.
//   - Path, when set, replaces the path (same method).
//   - Headers are merged.
type Override struct {
	Path    string            `json:"path,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    json.RawMessage   `json:"body,omitempty"`
}

// ErrOverride means the override can't be applied.
var ErrOverride = errors.New("experiment: invalid request_override")

// ParseOverride reads an override; unknown fields are refused (an agent can't smuggle options).
func ParseOverride(raw json.RawMessage) (Override, error) {
	var o Override
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&o); err != nil {
		return o, fmt.Errorf("%w: %v", ErrOverride, err)
	}
	if o.Path != "" && !strings.HasPrefix(o.Path, "/") {
		return o, fmt.Errorf("%w: path %q", ErrOverride, o.Path)
	}
	if o.Path == "" && len(o.Headers) == 0 && len(o.Body) == 0 {
		return o, fmt.Errorf("%w: changes nothing", ErrOverride)
	}
	return o, nil
}

// Apply returns req with the override applied. The original is not modified.
func Apply(req runnerapi.RequestSpec, o Override) (runnerapi.RequestSpec, error) {
	out := req
	if o.Path != "" {
		out.Path = o.Path
	}
	if len(o.Headers) > 0 {
		out.Headers = map[string]string{}
		for k, v := range req.Headers {
			out.Headers[k] = v
		}
		for k, v := range o.Headers {
			out.Headers[k] = v
		}
	}
	if len(o.Body) > 0 {
		var base, patch any
		if len(req.Body) > 0 {
			if err := json.Unmarshal(req.Body, &base); err != nil {
				return out, fmt.Errorf("%w: request body: %v", ErrOverride, err)
			}
		}
		if err := json.Unmarshal(o.Body, &patch); err != nil {
			return out, fmt.Errorf("%w: body: %v", ErrOverride, err)
		}
		merged, err := json.Marshal(mergePatch(base, patch))
		if err != nil {
			return out, err
		}
		out.Body = merged
	}
	return out, nil
}

// mergePatch implements RFC 7396.
func mergePatch(target, patch any) any {
	p, ok := patch.(map[string]any)
	if !ok {
		return patch
	}
	t, ok := target.(map[string]any)
	if !ok {
		t = map[string]any{}
	} else {
		cp := make(map[string]any, len(t))
		for k, v := range t {
			cp[k] = v
		}
		t = cp
	}
	for k, v := range p {
		if v == nil {
			delete(t, k)
			continue
		}
		t[k] = mergePatch(t[k], v)
	}
	return t
}

// crashClasses are outcomes that count as "still failing": the change moved the crash, it
// did not remove it.
var crashClasses = map[string]bool{
	replay.OutcomeHTTP500Recovered: true, replay.OutcomeProcessCrash: true, replay.OutcomeResourceKilled: true,
	replay.OutcomeTimeout: true, replay.OutcomeTransportFailure: true, replay.OutcomePartialResponse: true,
}

// Result is the deterministic verdict on one experiment.
type Result struct {
	Supported bool   `json:"supported"`
	Reason    string `json:"reason"`
}

// Evaluate decides an experiment from trusted observations: expected is the incident's strict
// signature (which the baseline reproduced), observed is the experiment run's signature.
func Evaluate(expected, observed replay.Signature, incomplete string) Result {
	if incomplete != "" {
		return Result{false, "experiment incomplete: " + incomplete}
	}
	m := replay.Match(expected, observed)
	switch {
	case m.Status == replay.Matched:
		return Result{false, "the original failure still occurs with the change"}
	case crashClasses[observed.OutcomeClass]:
		return Result{false, "the change replaced the failure with another one: " + observed.OutcomeClass}
	case observed.OutcomeClass == "":
		return Result{false, "no outcome observed"}
	default:
		return Result{true, "the original failure disappears and the service answers " + observed.OutcomeClass}
	}
}
