// Package agentclient is the worker's only caller of the Python agent service (design doc §12,
// §33.14, review F-7/F-9/F-14, docs/WORK_SPLIT.md "The agent service boundary").
//
// It computes the replay key from content (internal/agentkey), sends a deterministic
// idempotency key and the remaining deadline, and trusts nothing in the answer until it has
// validated it against contracts/agent-io.schema.json and checked that it answers this exact
// request: same role, same replay key, and a provenance that matches the LLM mode.
package agentclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"timemachine/backend/internal/agentkey"
	"timemachine/backend/internal/storage"
)

// Errors. An AgentError from the service is returned as *ServiceError.
var (
	ErrInvalidResponse = errors.New("agentclient: response does not match contracts/agent-io.schema.json")
	ErrWrongAnswer     = errors.New("agentclient: response does not answer this request")
	// ErrNotSent wraps every refusal before the request left the worker, so the budget can
	// release its reservation. Any other error may have reached the service.
	ErrNotSent = errors.New("agentclient: not sent")
)

// ServiceError is an AgentError the service returned (RECORDED_RESPONSE_UNAVAILABLE, ...).
type ServiceError struct {
	Code    string `json:"error_code"`
	Message string `json:"message"`
}

func (e *ServiceError) Error() string { return "agent service: " + e.Code + ": " + e.Message }

// IsUnavailableRecording reports a replay miss: never retried, never replaced by a near match.
func IsUnavailableRecording(err error) bool {
	var se *ServiceError
	return errors.As(err, &se) && se.Code == "RECORDED_RESPONSE_UNAVAILABLE"
}

// Client calls POST {BaseURL}/agents/{role}.
type Client struct {
	BaseURL string
	HTTP    *http.Client
	schema  *jsonschema.Schema
}

// New compiles the agent contract from repoRoot.
func New(repoRoot, baseURL string) (*Client, error) {
	path := filepath.Join(repoRoot, "contracts", "agent-io.schema.json")
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open agent contract: %w", err)
	}
	defer f.Close()
	doc, err := jsonschema.UnmarshalJSON(f)
	if err != nil {
		return nil, fmt.Errorf("parse agent contract: %w", err)
	}
	c := jsonschema.NewCompiler()
	c.AssertFormat()
	if err := c.AddResource(path, doc); err != nil {
		return nil, err
	}
	s, err := c.Compile(path)
	if err != nil {
		return nil, fmt.Errorf("compile agent contract: %w", err)
	}
	return &Client{BaseURL: strings.TrimRight(baseURL, "/"), HTTP: &http.Client{}, schema: s}, nil
}

// Call is one agent request.
type Call struct {
	Role            string // detective | defense | prosecutor
	InvestigationID string
	PromptVersion   string
	PolicyVersion   string
	Model           agentkey.Model
	LLMMode         string // live | replay
	CandidateHash   string // the patch tree hash for roles that judge a candidate
	Attempt         int    // 1-3 for the defense; 0 omits it
	Deadline        time.Duration
	// MaxProviderRequests is the provider-request allowance the worker reserved for this call
	// (design §35.5); 0 omits it, which the service reads as 6 (DEC-052). It is not part of the
	// replay or idempotency key.
	MaxProviderRequests int
	// Evidence is labelled and keyed by agentkey; Fields are the role's other request fields
	// (incident_summary, hypotheses, contract_yaml, ...), sent as-is.
	Evidence []agentkey.Labeled
	Fields   map[string]any
}

// Response is a validated agent answer.
type Response struct {
	Role       string
	ReplayKey  string
	Provenance string          // LIVE | REPLAY
	Recording  json.RawMessage // set for REPLAY (origin, model, recorded_at, prompt_hash)
	Body       json.RawMessage // the full validated response
	// ProviderRequests is how many provider requests the service sent (0 for a replay hit), or
	// nil when the response does not say; the budget then charges the whole allowance (DEC-052).
	ProviderRequests *int
}

// maxDeadline is the contract's upper bound for deadline_ms.
const maxDeadline = 120 * time.Second

// Do sends the call and validates the answer. The replay key covers role, prompt version,
// model, evidence set, candidate, policy (§33.14) and the request fields (DEC-032); the
// idempotency key is derived from the
// investigation, role, attempt and replay key, so a retried call is the same call (F-14).
func (c *Client) Do(ctx context.Context, call Call) (Response, error) {
	body, key, deadline, err := c.prepare(ctx, call)
	if err != nil {
		return Response{}, fmt.Errorf("%w: %w", ErrNotSent, err)
	}
	hctx, cancel := context.WithTimeout(ctx, deadline+2*time.Second)
	defer cancel()
	hreq, err := http.NewRequestWithContext(hctx, http.MethodPost, c.BaseURL+"/agents/"+call.Role, bytes.NewReader(body))
	if err != nil {
		return Response{}, fmt.Errorf("%w: %w", ErrNotSent, err)
	}
	hreq.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(hreq)
	if err != nil {
		return Response{}, fmt.Errorf("agentclient: %s call: %w", call.Role, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return Response{}, err
	}
	return c.check(raw, call, key)
}

// prepare builds and validates the request body; nothing is sent.
func (c *Client) prepare(ctx context.Context, call Call) (body []byte, key string, deadline time.Duration, err error) {
	setHash, err := agentkey.SetHash(call.Evidence)
	if err != nil {
		return nil, "", 0, err
	}
	fieldsHash, err := agentkey.FieldsHash(call.Fields)
	if err != nil {
		return nil, "", 0, err
	}
	key, err = agentkey.ReplayKey(agentkey.KeyInput{
		Role: call.Role, PromptVersion: call.PromptVersion, Model: call.Model, EvidenceSetHash: setHash,
		CandidateHash: call.CandidateHash, PolicyVersion: call.PolicyVersion, FieldsHash: fieldsHash,
	})
	if err != nil {
		return nil, "", 0, err
	}
	idem, err := storage.CanonicalDigest(map[string]any{"inv": call.InvestigationID, "role": call.Role, "attempt": call.Attempt, "key": key})
	if err != nil {
		return nil, "", 0, err
	}
	deadline = call.Deadline
	if d, ok := ctx.Deadline(); ok && time.Until(d) < deadline {
		deadline = time.Until(d)
	}
	deadline = min(deadline, maxDeadline)
	if deadline < time.Millisecond {
		return nil, "", 0, fmt.Errorf("agentclient: no time left for the %s call", call.Role)
	}

	meta := map[string]any{
		"investigation_id": call.InvestigationID, "prompt_version": call.PromptVersion, "policy_version": call.PolicyVersion,
		"llm_mode": call.LLMMode, "replay_key": key, "idempotency_key": "idem_" + strings.TrimPrefix(idem, "sha256:")[:40],
		"deadline_ms": deadline.Milliseconds(), "max_output_tokens": call.Model.MaxOutputTokens,
	}
	if call.Attempt > 0 {
		meta["attempt_number"] = call.Attempt
	}
	if call.MaxProviderRequests != 0 {
		meta["max_provider_requests"] = call.MaxProviderRequests // the schema bounds it to 1-6
	}
	req := map[string]any{"role": call.Role, "meta": meta}
	for k, v := range call.Fields {
		req[k] = v
	}
	if len(call.Evidence) > 0 {
		req["evidence"] = call.Evidence
	}
	body, err = json.Marshal(req)
	if err != nil {
		return nil, "", 0, err
	}
	if err := c.validate(body); err != nil {
		return nil, "", 0, fmt.Errorf("agentclient: refusing to send an invalid %s request: %w", call.Role, err)
	}
	return body, key, deadline, nil
}

func (c *Client) validate(b []byte) error {
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(b))
	if err != nil {
		return err
	}
	return c.schema.Validate(inst)
}

// check validates raw and confirms it answers this call.
func (c *Client) check(raw []byte, call Call, key string) (Response, error) {
	if err := c.validate(raw); err != nil {
		return Response{}, fmt.Errorf("%w: %v", ErrInvalidResponse, err)
	}
	var probe struct {
		ErrorCode string `json:"error_code"`
		Message   string `json:"message"`
		Role      string `json:"role"`
		Meta      struct {
			Provenance       string          `json:"provenance"`
			ReplayKey        string          `json:"replay_key"`
			Recording        json.RawMessage `json:"recording"`
			ProviderRequests *int            `json:"provider_requests"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(raw, &probe); err != nil {
		return Response{}, fmt.Errorf("%w: %v", ErrInvalidResponse, err)
	}
	if probe.ErrorCode != "" {
		return Response{}, &ServiceError{Code: probe.ErrorCode, Message: probe.Message}
	}
	wantProv := map[string]string{"live": "LIVE", "replay": "REPLAY"}[call.LLMMode]
	switch {
	case probe.Role != call.Role:
		return Response{}, fmt.Errorf("%w: role %q, asked %q", ErrWrongAnswer, probe.Role, call.Role)
	case probe.Meta.ReplayKey != key:
		return Response{}, fmt.Errorf("%w: replay key %s, asked %s", ErrWrongAnswer, probe.Meta.ReplayKey, key)
	case probe.Meta.Provenance != wantProv:
		return Response{}, fmt.Errorf("%w: provenance %s in %s mode", ErrWrongAnswer, probe.Meta.Provenance, call.LLMMode)
	}
	return Response{Role: probe.Role, ReplayKey: key, Provenance: probe.Meta.Provenance, Recording: probe.Meta.Recording, Body: raw,
		ProviderRequests: probe.Meta.ProviderRequests}, nil
}
