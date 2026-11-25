package tmsdk

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path"
	"runtime"
	"strings"
)

// DefaultMaxBodyBytes caps how much of a request body is captured (the app still reads it all).
const DefaultMaxBodyBytes = 64 << 10

// maxFrames caps the captured stack depth.
const maxFrames = 32

// DefaultHeaderAllowlist lists the only request headers captured. Authorization, cookies and
// everything else are never captured (§6.1).
var DefaultHeaderAllowlist = []string{"Content-Type", "Idempotency-Key", "X-Request-Id"}

// Config configures the recover middleware.
type Config struct {
	Service      string
	Environment  string // production | staging | development
	DeploymentID string // the deployment actually serving this process (§6.2)
	ProducerID   string // stable per process, e.g. hostname + deployment

	// AppModulePrefix marks in-app frames and is stripped from function names and file paths,
	// e.g. "paymentservice/".
	AppModulePrefix string

	Sink  Sink  // where events go; required
	Clock Clock // defaults to SystemClock

	MaxBodyBytes    int64    // defaults to DefaultMaxBodyBytes
	HeaderAllowlist []string // defaults to DefaultHeaderAllowlist

	// Redact rewrites the captured request before it leaves the process. Ingestion redacts
	// again (§6.1); this is the producer-side pass. Optional.
	Redact func(*Request)

	// NewID generates event and trace IDs. Defaults to RandomID.
	NewID func(prefix string) string
}

func (c *Config) defaults() {
	if c.Clock == nil {
		c.Clock = SystemClock{}
	}
	if c.MaxBodyBytes <= 0 {
		c.MaxBodyBytes = DefaultMaxBodyBytes
	}
	if c.HeaderAllowlist == nil {
		c.HeaderAllowlist = DefaultHeaderAllowlist
	}
	if c.NewID == nil {
		c.NewID = RandomID
	}
}

// Recover wraps a handler (normally the whole ServeMux) so that:
//   - a panic before the response is committed becomes HTTP 500 with a JSON error body and an
//     http_request_failed event with outcome HTTP_500_RECOVERED;
//   - a panic after the response is committed is reported as PARTIAL_RESPONSE;
//   - any 5xx response without a panic is also reported.
//
// Without this, net/http recovers the panic itself and closes the connection, so the client sees
// EOF instead of HTTP 500 and a replay cannot match (§32.1 #1). http.ErrAbortHandler is re-panicked
// so deliberate aborts keep their standard behavior.
func Recover(cfg Config) func(http.Handler) http.Handler {
	if cfg.Sink == nil {
		panic("tmsdk: Config.Sink is required")
	}
	cfg.defaults()
	allow := make([]string, len(cfg.HeaderAllowlist))
	for i, h := range cfg.HeaderAllowlist {
		allow[i] = http.CanonicalHeaderKey(h)
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			captured, complete := captureBody(r, cfg.MaxBodyBytes)
			sw := &statusWriter{ResponseWriter: w}
			traceID := traceIDFrom(r, cfg.NewID)

			defer func() {
				rec := recover()
				if rec == nil {
					if sw.status >= 500 {
						cfg.emit(r, captured, complete, traceID, allow, &Response{Status: sw.status}, nil)
					}
					return
				}
				if rec == http.ErrAbortHandler { //nolint:errorlint // sentinel compared by identity, as net/http does
					panic(rec)
				}
				errInfo := panicInfo(rec, cfg.AppModulePrefix)
				resp := &Response{Status: http.StatusInternalServerError, OutcomeClass: OutcomeHTTP500Recovered}
				if sw.wroteHeader {
					resp = &Response{Status: sw.status, OutcomeClass: OutcomePartialResponse}
				} else {
					writeInternalError(sw)
				}
				cfg.emit(r, captured, complete, traceID, allow, resp, errInfo)
			}()

			next.ServeHTTP(sw, r)
		})
	}
}

func (cfg *Config) emit(r *http.Request, body json.RawMessage, bodyStatus, traceID string, allow []string, resp *Response, errInfo *ErrorInfo) {
	req := &Request{
		Method:        r.Method,
		Path:          r.URL.Path,
		RouteTemplate: routeTemplate(r),
		Query:         firstValues(r.URL.Query()),
		Headers:       allowedHeaders(r.Header, allow),
		Body:          body,
	}
	if cfg.Redact != nil {
		cfg.Redact(req)
	}
	cfg.Sink.Enqueue(Event{
		EventID:             cfg.NewID("evt_"),
		ProducerID:          cfg.ProducerID,
		EventType:           EventHTTPRequestFailed,
		SchemaVersion:       SchemaVersion,
		Service:             cfg.Service,
		Environment:         cfg.Environment,
		DeploymentID:        cfg.DeploymentID,
		TraceID:             traceID,
		OccurredAt:          cfg.Clock.Now().UTC(),
		Request:             req,
		Response:            resp,
		Error:               errInfo,
		CaptureCompleteness: map[string]string{"request_body": bodyStatus},
	})
}

// captureBody reads up to limit bytes for evidence and restores the full body for the app.
func captureBody(r *http.Request, limit int64) (json.RawMessage, string) {
	if r.Body == nil || r.Body == http.NoBody {
		return nil, StatusCaptured
	}
	buf, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		// Give the app the bytes that were read plus the rest of the stream; evidence is missing.
		r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(buf), r.Body))
		return nil, StatusMissing
	}
	r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(buf), r.Body))
	if int64(len(buf)) > limit {
		return nil, StatusMissing
	}
	if len(buf) == 0 {
		return nil, StatusCaptured
	}
	if json.Valid(buf) {
		return json.RawMessage(bytes.Clone(buf)), StatusCaptured
	}
	// Malformed JSON is itself evidence: keep it as a JSON string so the request stays replayable.
	quoted, err := json.Marshal(string(buf))
	if err != nil {
		return nil, StatusMissing
	}
	return quoted, StatusCaptured
}

// routeTemplate returns the ServeMux pattern that matched (Go 1.23+ sets r.Pattern in place).
func routeTemplate(r *http.Request) string {
	if r.Pattern == "" {
		return ""
	}
	// Patterns look like "POST /api/payments/{id}/refund"; keep only the path part.
	if i := strings.IndexByte(r.Pattern, ' '); i >= 0 {
		return r.Pattern[i+1:]
	}
	return r.Pattern
}

func traceIDFrom(r *http.Request, newID func(string) string) string {
	// W3C traceparent: version-traceid-parentid-flags
	if tp := r.Header.Get("Traceparent"); tp != "" {
		if parts := strings.Split(tp, "-"); len(parts) == 4 && len(parts[1]) == 32 {
			return parts[1]
		}
	}
	if id := r.Header.Get("X-Request-Id"); id != "" {
		return id
	}
	return newID("trc_")
}

func firstValues(v map[string][]string) map[string]string {
	if len(v) == 0 {
		return nil
	}
	out := make(map[string]string, len(v))
	for k, vals := range v {
		if len(vals) > 0 {
			out[k] = vals[0]
		}
	}
	return out
}

func allowedHeaders(h http.Header, allow []string) map[string]string {
	out := map[string]string{}
	for _, k := range allow {
		if v := h.Get(k); v != "" {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func writeInternalError(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusInternalServerError)
	_, _ = w.Write([]byte(`{"error":{"code":"INTERNAL","message":"internal server error"}}`))
}

// panicInfo converts a recovered value and the current stack into ErrorInfo.
func panicInfo(rec any, appPrefix string) *ErrorInfo {
	typ, msg := classify(rec)
	return &ErrorInfo{Type: typ, Message: msg, Frames: stackFrames(appPrefix)}
}

func classify(rec any) (typ, msg string) {
	switch v := rec.(type) {
	case runtime.Error:
		// v.Error() is "runtime error: integer divide by zero"; the signature form (§32.2) is
		// "runtime.Error: integer divide by zero".
		return "runtime.Error: " + strings.TrimPrefix(v.Error(), "runtime error: "), v.Error()
	case error:
		return fmt.Sprintf("%T", v), v.Error()
	case string:
		return "panic(string)", v
	default:
		return fmt.Sprintf("panic(%T)", v), fmt.Sprint(v)
	}
}

const sdkPackage = "timemachine/sdk."

// stackFrames walks the panicking goroutine's stack from inside the deferred recover. Runtime
// and SDK frames are skipped; application frames are marked in_app.
func stackFrames(appPrefix string) []Frame {
	pcs := make([]uintptr, 64)
	n := runtime.Callers(3, pcs)
	iter := runtime.CallersFrames(pcs[:n])
	var frames []Frame
	for {
		f, more := iter.Next()
		fn := f.Function
		skip := fn == "" || strings.HasPrefix(fn, "runtime.") || strings.HasPrefix(fn, sdkPackage)
		if !skip {
			inApp := appPrefix != "" && strings.HasPrefix(fn, appPrefix)
			file := trimFile(f.File, appPrefix)
			if inApp {
				file = moduleRelativeFile(fn, f.File, appPrefix)
			}
			frames = append(frames, Frame{
				Function: strings.TrimPrefix(fn, appPrefix),
				File:     file,
				Line:     f.Line,
				InApp:    inApp,
			})
			if len(frames) == maxFrames {
				break
			}
		}
		if !more {
			break
		}
	}
	return frames
}

// moduleRelativeFile returns the in-app file path relative to the module root, derived from the
// function's package path, so the result is identical with or without -trimpath and on any
// machine or OS: "paymentservice/payment.CalculateInstallment" + ".../payment/installment.go"
// gives "payment/installment.go". The strict replay signature compares this path (§33.4), so it
// must not depend on build flags or checkout location (review finding F-1, SYSTEMS.md ERR-019).
func moduleRelativeFile(fn, file, appPrefix string) string {
	module := strings.TrimSuffix(appPrefix, "/")
	pkg := packagePath(fn)
	base := path.Base(strings.ReplaceAll(file, `\`, "/"))
	switch {
	case pkg == module:
		return base
	case strings.HasPrefix(pkg, module+"/"):
		return pkg[len(module)+1:] + "/" + base
	default:
		return trimFile(file, appPrefix)
	}
}

// packagePath extracts the import path from a runtime function name:
// "paymentservice/payment.(*Service).Create.func1" -> "paymentservice/payment".
func packagePath(fn string) string {
	slash := strings.LastIndex(fn, "/")
	dot := strings.Index(fn[slash+1:], ".")
	if dot < 0 {
		return fn
	}
	return fn[:slash+1+dot]
}

// trimFile is the fallback for frames outside the application module: it strips everything up
// to the module prefix when present (as with -trimpath), otherwise returns the path unchanged.
func trimFile(file, appPrefix string) string {
	if appPrefix != "" {
		if i := strings.Index(file, appPrefix); i >= 0 {
			return file[i+len(appPrefix):]
		}
	}
	return file
}

// statusWriter records the status code and whether the response has been committed.
type statusWriter struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (w *statusWriter) WriteHeader(code int) {
	if !w.wroteHeader {
		w.status = code
		w.wroteHeader = true
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the underlying writer (Flush, deadlines).
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
