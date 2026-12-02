package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/deployment"
	"timemachine/backend/internal/storage"
)

// MaxBodyBytes is the largest delivery read (§32.9: 256 KB, like every other request body).
const MaxBodyBytes = 256 << 10

// Header limits, as in the contract.
const (
	maxEventLen    = 64
	maxDeliveryLen = 128
)

// Delivery outcomes (github_deliveries.outcome and WebhookResult.outcome).
const (
	OutcomeProcessed         = "PROCESSED"
	OutcomeIgnored           = "IGNORED"
	OutcomeUnknownRepository = "UNKNOWN_REPOSITORY"
	OutcomeDuplicate         = "DUPLICATE"
	outcomeProcessing        = "PROCESSING"
)

var (
	shaRE    = regexp.MustCompile(`^[0-9a-f]{40}$`)
	digestRE = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

// Webhook serves POST /webhooks/github. It is mounted ahead of the OpenAPI router because the
// signature covers the raw bytes, and nothing may parse the body before it is verified.
type Webhook struct {
	Pool        *pgxpool.Pool
	Secret      []byte
	Deployments *deployment.Service
	Log         *slog.Logger
}

// Result is the contract's WebhookResult.
type Result struct {
	DeliveryID      string `json:"delivery_id"`
	Event           string `json:"event"`
	Outcome         string `json:"outcome"`
	Detail          string `json:"detail,omitempty"`
	CommitsRecorded *int   `json:"commits_recorded,omitempty"`
	DeploymentID    string `json:"deployment_id,omitempty"`
}

type errorBody struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id"`
}

// invalidPayload is a verified delivery GitHub should not have sent: 400, nothing stored.
type invalidPayload struct{ msg string }

func (e invalidPayload) Error() string { return e.msg }

func invalid(format string, args ...any) error { return invalidPayload{fmt.Sprintf(format, args...)} }

func (w *Webhook) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	reqID := r.Header.Get("X-Request-Id")
	if reqID == "" || len(reqID) > 128 {
		reqID = storage.NewID("req")
	}
	rw.Header().Set("X-Request-Id", reqID)
	fail := func(status int, code, msg string) {
		writeJSON(rw, status, errorBody{Code: code, Message: msg, RequestID: reqID})
	}

	if r.Method != http.MethodPost {
		fail(http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "use POST")
		return
	}
	if len(w.Secret) == 0 {
		fail(http.StatusServiceUnavailable, "WEBHOOK_NOT_CONFIGURED", "no webhook secret is configured, so no delivery can be verified")
		return
	}
	if r.ContentLength > MaxBodyBytes {
		fail(http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "request body exceeds 256 KB")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, MaxBodyBytes+1))
	if err != nil {
		fail(http.StatusBadRequest, "INVALID_REQUEST", "the body could not be read")
		return
	}
	if len(body) > MaxBodyBytes {
		fail(http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "request body exceeds 256 KB")
		return
	}
	if err := VerifySignature(w.Secret, body, r.Header.Get("X-Hub-Signature-256")); err != nil {
		fail(http.StatusUnauthorized, "INVALID_SIGNATURE", err.Error())
		return
	}
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		fail(http.StatusUnsupportedMediaType, "UNSUPPORTED_MEDIA_TYPE", "configure the webhook with content type application/json")
		return
	}
	event, id := r.Header.Get("X-GitHub-Event"), r.Header.Get("X-GitHub-Delivery")
	if event == "" || len(event) > maxEventLen || id == "" || len(id) > maxDeliveryLen {
		fail(http.StatusBadRequest, "MISSING_HEADER", "X-GitHub-Event (1 to 64 characters) and X-GitHub-Delivery (1 to 128) are required")
		return
	}
	if !json.Valid(body) {
		fail(http.StatusBadRequest, "INVALID_PAYLOAD", "the body is not JSON")
		return
	}

	res, status, err := w.handle(r.Context(), event, id, body)
	var bad invalidPayload
	switch {
	case errors.As(err, &bad):
		fail(http.StatusBadRequest, "INVALID_PAYLOAD", bad.msg)
	case errors.Is(err, deployment.ErrConflict):
		fail(http.StatusConflict, "DEPLOYMENT_CONFLICT", err.Error())
	case err != nil:
		if w.Log != nil {
			w.Log.Error("github webhook", "delivery", id, "event", event, "error", err, "request_id", reqID)
		}
		fail(http.StatusInternalServerError, "INTERNAL", "internal error")
	default:
		writeJSON(rw, status, res)
	}
}

func writeJSON(rw http.ResponseWriter, status int, v any) {
	rw.Header().Set("Content-Type", "application/json")
	rw.WriteHeader(status)
	_ = json.NewEncoder(rw).Encode(v)
}

func statusOf(outcome string) int {
	if outcome == OutcomeProcessed || outcome == OutcomeDuplicate {
		return http.StatusOK
	}
	return http.StatusAccepted
}

func (w *Webhook) handle(ctx context.Context, event, id string, body []byte) (Result, int, error) {
	res := Result{DeliveryID: id, Event: event}
	switch event {
	case "push":
		return w.push(ctx, res, body)
	case "deployment_status":
		return w.deploymentStatus(ctx, res, body)
	default:
		return w.record(ctx, res, "", OutcomeIgnored, "event type "+event+" is not handled")
	}
}

// record stores a delivery that needs no effect. A delivery ID seen before is a DUPLICATE.
func (w *Webhook) record(ctx context.Context, res Result, repo, outcome, detail string) (Result, int, error) {
	tag, err := w.Pool.Exec(ctx, `INSERT INTO github_deliveries (delivery_id, event, repository, outcome, detail)
		VALUES ($1, $2, NULLIF($3, ''), $4, NULLIF($5, '')) ON CONFLICT (delivery_id) DO NOTHING`,
		res.DeliveryID, res.Event, repo, outcome, detail)
	if err != nil {
		return res, 0, fmt.Errorf("github: store delivery: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return duplicate(res), http.StatusOK, nil
	}
	res.Outcome, res.Detail = outcome, detail
	return res, statusOf(outcome), nil
}

func duplicate(res Result) Result {
	return Result{DeliveryID: res.DeliveryID, Event: res.Event, Outcome: OutcomeDuplicate,
		Detail: "this delivery was received before; nothing was done again"}
}

type repoRef struct{ id, projectID string }

// repository finds the registered GitHub repository by its full name ("owner/name").
func (w *Webhook) repository(ctx context.Context, fullName string) (repoRef, bool, error) {
	var ref repoRef
	err := w.Pool.QueryRow(ctx, `SELECT id, project_id FROM repositories WHERE provider = 'github' AND name = $1`, fullName).
		Scan(&ref.id, &ref.projectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ref, false, nil
	}
	if err != nil {
		return ref, false, fmt.Errorf("github: find repository: %w", err)
	}
	return ref, true, nil
}

type pushPayload struct {
	Repository struct {
		FullName string `json:"full_name"`
	} `json:"repository"`
	Commits []struct {
		ID        string `json:"id"`
		Message   string `json:"message"`
		Timestamp string `json:"timestamp"`
		Author    struct {
			Name string `json:"name"`
		} `json:"author"`
	} `json:"commits"`
}

type pushCommit struct {
	sha, author, message string
	at                   time.Time
}

// push records the pushed commits against the registered repository. The commit message is
// stored as untrusted text (it may carry prompt injection, §33.14). A push payload does not name
// each commit's parent, so parent_sha stays unknown rather than guessed.
func (w *Webhook) push(ctx context.Context, res Result, body []byte) (Result, int, error) {
	var p pushPayload
	if err := json.Unmarshal(body, &p); err != nil {
		return res, 0, invalid("push payload: %v", err)
	}
	if p.Repository.FullName == "" {
		return res, 0, invalid("push payload: repository.full_name is missing")
	}
	commits := make([]pushCommit, 0, len(p.Commits))
	for i, c := range p.Commits {
		if !shaRE.MatchString(c.ID) {
			return res, 0, invalid("push payload: commits[%d].id is not a 40-character lower-case sha", i)
		}
		at, err := time.Parse(time.RFC3339, c.Timestamp)
		if err != nil {
			return res, 0, invalid("push payload: commits[%d].timestamp: %v", i, err)
		}
		commits = append(commits, pushCommit{sha: c.ID, author: c.Author.Name, message: c.Message, at: at.UTC()})
	}
	repo, ok, err := w.repository(ctx, p.Repository.FullName)
	if err != nil {
		return res, 0, err
	}
	if !ok {
		return w.record(ctx, res, p.Repository.FullName, OutcomeUnknownRepository, "repository "+p.Repository.FullName+" is not registered")
	}

	recorded := 0
	dup := false
	err = pgx.BeginFunc(ctx, w.Pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `INSERT INTO github_deliveries (delivery_id, event, repository, outcome)
			VALUES ($1, $2, $3, $4) ON CONFLICT (delivery_id) DO NOTHING`,
			res.DeliveryID, res.Event, p.Repository.FullName, OutcomeProcessed)
		if err != nil {
			return fmt.Errorf("github: store delivery: %w", err)
		}
		if tag.RowsAffected() == 0 {
			dup = true
			return nil
		}
		for _, c := range commits {
			tag, err := tx.Exec(ctx, `INSERT INTO commits (id, repository_id, sha, author, message, committed_at)
				VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT DO NOTHING`,
				storage.StableID("cmt", repo.id, c.sha), repo.id, c.sha, c.author, c.message, c.at)
			if err != nil {
				return fmt.Errorf("github: record commit %s: %w", c.sha, err)
			}
			recorded += int(tag.RowsAffected())
		}
		return nil
	})
	if err != nil {
		return res, 0, err
	}
	if dup {
		return duplicate(res), http.StatusOK, nil
	}
	res.Outcome, res.CommitsRecorded = OutcomeProcessed, &recorded
	return res, http.StatusOK, nil
}

type deploymentPayload struct {
	DeploymentStatus struct {
		State     string `json:"state"`
		CreatedAt string `json:"created_at"`
	} `json:"deployment_status"`
	Deployment struct {
		ID          int64           `json:"id"`
		SHA         string          `json:"sha"`
		Environment string          `json:"environment"`
		Payload     json.RawMessage `json:"payload"`
	} `json:"deployment"`
	Repository struct {
		FullName string `json:"full_name"`
	} `json:"repository"`
}

// deploymentExtras are the optional fields a deploy workflow may put in deployment.payload.
type deploymentExtras struct {
	Service     string `json:"service"`
	ImageDigest string `json:"image_digest"`
}

var environments = map[string]bool{"production": true, "staging": true, "development": true}

// deploymentStatus maps a successful GitHub deployment to the existing deployment registration
// (I06): service, environment, commit and time. Anything it cannot map exactly is ignored and
// says why; it never guesses a service or an environment.
func (w *Webhook) deploymentStatus(ctx context.Context, res Result, body []byte) (Result, int, error) {
	var p deploymentPayload
	if err := json.Unmarshal(body, &p); err != nil {
		return res, 0, invalid("deployment_status payload: %v", err)
	}
	if p.Repository.FullName == "" || p.Deployment.ID <= 0 {
		return res, 0, invalid("deployment_status payload: repository.full_name and a positive deployment.id are required")
	}
	if !shaRE.MatchString(p.Deployment.SHA) {
		return res, 0, invalid("deployment_status payload: deployment.sha is not a 40-character lower-case sha")
	}
	at, err := time.Parse(time.RFC3339, p.DeploymentStatus.CreatedAt)
	if err != nil {
		return res, 0, invalid("deployment_status payload: deployment_status.created_at: %v", err)
	}
	extras, err := parseExtras(p.Deployment.Payload)
	if err != nil {
		return res, 0, err
	}
	repo, ok, err := w.repository(ctx, p.Repository.FullName)
	if err != nil {
		return res, 0, err
	}
	if !ok {
		return w.record(ctx, res, p.Repository.FullName, OutcomeUnknownRepository, "repository "+p.Repository.FullName+" is not registered")
	}
	ignore := func(detail string) (Result, int, error) {
		return w.record(ctx, res, p.Repository.FullName, OutcomeIgnored, detail)
	}
	if p.DeploymentStatus.State != "success" {
		return ignore(fmt.Sprintf("state %q is not success; only finished deployments are registered", p.DeploymentStatus.State))
	}
	if !environments[p.Deployment.Environment] {
		return ignore(fmt.Sprintf("environment %q is not production, staging or development", p.Deployment.Environment))
	}
	service, why, err := w.serviceFor(ctx, repo, extras.Service)
	if err != nil {
		return res, 0, err
	}
	if service == "" {
		return ignore(why)
	}

	// Claim the delivery first: Register runs in its own transaction. If it fails, the claim is
	// released, so GitHub's redelivery (same delivery ID) is processed instead of refused.
	tag, err := w.Pool.Exec(ctx, `INSERT INTO github_deliveries (delivery_id, event, repository, outcome)
		VALUES ($1, $2, $3, $4) ON CONFLICT (delivery_id) DO NOTHING`,
		res.DeliveryID, res.Event, p.Repository.FullName, outcomeProcessing)
	if err != nil {
		return res, 0, fmt.Errorf("github: claim delivery: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return duplicate(res), http.StatusOK, nil
	}
	reg := deployment.Registration{
		ExternalID:  fmt.Sprintf("github-deployment-%d", p.Deployment.ID),
		Service:     service,
		Environment: p.Deployment.Environment,
		CommitSHA:   p.Deployment.SHA,
		DeployedAt:  at.UTC(),
	}
	if extras.ImageDigest != "" {
		reg.ImageDigest = &extras.ImageDigest
	}
	d, _, regErr := w.Deployments.Register(ctx, repo.projectID, reg)
	if regErr != nil {
		if _, err := w.Pool.Exec(context.WithoutCancel(ctx), `DELETE FROM github_deliveries WHERE delivery_id = $1 AND outcome = $2`,
			res.DeliveryID, outcomeProcessing); err != nil {
			return res, 0, errors.Join(regErr, fmt.Errorf("github: release delivery claim: %w", err))
		}
		return res, 0, regErr
	}
	if _, err := w.Pool.Exec(ctx, `UPDATE github_deliveries SET outcome = $2, detail = $3 WHERE delivery_id = $1`,
		res.DeliveryID, OutcomeProcessed, "deployment "+d.ID); err != nil {
		return res, 0, fmt.Errorf("github: finish delivery: %w", err)
	}
	res.Outcome, res.DeploymentID = OutcomeProcessed, d.ID
	return res, http.StatusOK, nil
}

// parseExtras reads deployment.payload, which GitHub passes through as an object or a JSON string.
func parseExtras(raw json.RawMessage) (deploymentExtras, error) {
	var x deploymentExtras
	if len(raw) == 0 || string(raw) == "null" || string(raw) == `""` {
		return x, nil
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		raw = json.RawMessage(s)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return x, invalid("deployment.payload is neither an object nor a JSON object string")
	}
	if v, ok := obj["service"]; ok {
		if err := json.Unmarshal(v, &x.Service); err != nil || x.Service == "" {
			return x, invalid("deployment.payload.service must be a non-empty string")
		}
	}
	if v, ok := obj["image_digest"]; ok {
		if err := json.Unmarshal(v, &x.ImageDigest); err != nil || !digestRE.MatchString(x.ImageDigest) {
			return x, invalid("deployment.payload.image_digest must look like sha256:<64 hex>")
		}
	}
	return x, nil
}

// serviceFor names the registered service the deployment belongs to: the one in the payload if it
// is on this repository, otherwise the repository's only service. Otherwise it says why not.
func (w *Webhook) serviceFor(ctx context.Context, repo repoRef, named string) (string, string, error) {
	rows, err := w.Pool.Query(ctx, `SELECT name FROM services WHERE repository_id = $1 AND project_id = $2 ORDER BY name`,
		repo.id, repo.projectID)
	if err != nil {
		return "", "", fmt.Errorf("github: services of repository: %w", err)
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return "", "", fmt.Errorf("github: services of repository: %w", err)
	}
	if named != "" {
		for _, n := range names {
			if n == named {
				return n, "", nil
			}
		}
		return "", fmt.Sprintf("service %q is not registered on this repository", named), nil
	}
	if len(names) == 1 {
		return names[0], "", nil
	}
	return "", fmt.Sprintf("the repository has %d registered services; name one in deployment.payload.service", len(names)), nil
}
