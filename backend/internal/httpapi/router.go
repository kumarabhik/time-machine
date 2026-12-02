// Package httpapi serves the control-plane REST API defined in contracts/openapi.yaml.
//
// Request pipeline: request id -> body size cap -> bearer auth -> OpenAPI request validation
// (schemas and security requirements come from the contract) -> generated strict handler.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/jackc/pgx/v5/pgxpool"
	nethttpmiddleware "github.com/oapi-codegen/nethttp-middleware"

	"timemachine/backend/internal/api/gen"
	"timemachine/backend/internal/auth"
	"timemachine/backend/internal/storage"
)

// MaxBodyBytes caps request bodies (§32.9: payload > 256 KB is 413).
const MaxBodyBytes = 256 << 10

// BasePath prefixes every route (§15).
const BasePath = "/api/v1"

type requestIDKey struct{}

// RequestID returns the id assigned to this request.
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

// NewRouter builds the full HTTP handler.
func NewRouter(srv gen.StrictServerInterface, resolver *auth.Resolver, log *slog.Logger) (http.Handler, error) {
	spec, err := gen.GetSwagger()
	if err != nil {
		return nil, fmt.Errorf("load embedded spec: %w", err)
	}
	// Match on path only: drop the "servers" host and trim the /api/v1 prefix instead.
	spec.Servers = nil

	validator := nethttpmiddleware.OapiRequestValidatorWithOptions(spec, &nethttpmiddleware.Options{
		Options: openapi3filter.Options{
			AuthenticationFunc: func(ctx context.Context, in *openapi3filter.AuthenticationInput) error {
				p, ok := auth.FromContext(in.RequestValidationInput.Request.Context())
				if !ok || !auth.SchemeAllows(in.SecuritySchemeName, p.Kind) {
					return errUnauthorized
				}
				return nil
			},
			MultiError: false,
		},
		ErrorHandlerWithOpts: func(ctx context.Context, err error, w http.ResponseWriter, r *http.Request, _ nethttpmiddleware.ErrorHandlerOpts) {
			writeValidationError(w, r, err)
		},
		SilenceServersWarning: true,
		DoNotValidateServers:  true,
		Prefix:                BasePath,
	})

	// Middlewares wrap outside-in in reverse order: the permission check runs first, so a refused
	// call is never audited (P2-21).
	var pool *pgxpool.Pool
	if s, ok := srv.(*Server); ok && s.Investigations != nil {
		pool = s.Investigations.Pool
	}
	strict := gen.NewStrictHandlerWithOptions(srv, []gen.StrictMiddlewareFunc{auditMiddleware(pool, log), requirePermission}, gen.StrictHTTPServerOptions{
		RequestErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			writeDecodeError(w, r, err)
		},
		ResponseErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			if errors.Is(err, errForbidden) {
				WriteError(w, r, http.StatusForbidden, "FORBIDDEN", "your role does not allow this (design §18.2)")
				return
			}
			if errors.Is(err, ErrNotImplemented) {
				WriteError(w, r, http.StatusNotImplemented, "NOT_IMPLEMENTED", "this endpoint is not implemented yet")
				return
			}
			log.Error("handler error", "path", r.URL.Path, "error", err, "request_id", RequestID(r.Context()))
			WriteError(w, r, http.StatusInternalServerError, "INTERNAL", "internal error")
		},
	})

	mux := http.NewServeMux()
	h := gen.HandlerWithOptions(strict, gen.StdHTTPServerOptions{
		BaseURL:    BasePath,
		BaseRouter: mux,
		ErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			WriteError(w, r, http.StatusBadRequest, "INVALID_PARAMETER", err.Error())
		},
	})

	var handler http.Handler = validator(h)
	// Guest demo sessions (DEC-063). Any other server implementation refuses guests (fail closed).
	sessions := (&Server{}).withDemoSession
	if s, ok := srv.(*Server); ok {
		sessions = s.withDemoSession
	}
	handler = sessions(handler)
	handler = auth.Middleware(resolver)(handler)
	handler = limitBody(handler)
	handler = withRequestID(handler)
	return handler, nil
}

var errUnauthorized = errors.New("missing or invalid token for this endpoint")

// ErrNotImplemented marks endpoints scheduled for later roadmap days.
var ErrNotImplemented = errors.New("not implemented")

func withRequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-Id")
		if id == "" || len(id) > 128 {
			id = storage.NewID("req")
		}
		w.Header().Set("X-Request-Id", id)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestIDKey{}, id)))
	})
}

func limitBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength > MaxBodyBytes {
			WriteError(w, r, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "request body exceeds 256 KB")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, MaxBodyBytes)
		next.ServeHTTP(w, r)
	})
}

// WriteError writes the contract's Error schema.
func WriteError(w http.ResponseWriter, r *http.Request, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(gen.Error{Code: code, Message: message, RequestId: RequestID(r.Context())})
}

func writeDecodeError(w http.ResponseWriter, r *http.Request, err error) {
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		WriteError(w, r, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "request body exceeds 256 KB")
		return
	}
	WriteError(w, r, http.StatusBadRequest, "MALFORMED_JSON", "request body is not valid JSON")
}

// writeValidationError maps OpenAPI validation failures to stable codes (§32.9).
func writeValidationError(w http.ResponseWriter, r *http.Request, err error) {
	var secErr *openapi3filter.SecurityRequirementsError
	if errors.As(err, &secErr) {
		WriteError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", errUnauthorized.Error())
		return
	}
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		WriteError(w, r, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "request body exceeds 256 KB")
		return
	}
	var reqErr *openapi3filter.RequestError
	if errors.As(err, &reqErr) && reqErr.RequestBody != nil {
		var parseErr *openapi3filter.ParseError
		if errors.As(err, &parseErr) {
			WriteError(w, r, http.StatusBadRequest, "MALFORMED_JSON", "request body is not valid JSON")
			return
		}
		var schemaErr *openapi3.SchemaError
		if errors.As(err, &schemaErr) {
			pointer := "/" + strings.Join(schemaErr.JSONPointer(), "/")
			if strings.HasSuffix(pointer, "/schema_version") {
				WriteError(w, r, http.StatusUnprocessableEntity, "UNSUPPORTED_SCHEMA_VERSION", "schema_version is not supported")
				return
			}
			WriteError(w, r, http.StatusUnprocessableEntity, "VALIDATION_FAILED", fmt.Sprintf("%s: %s", pointer, schemaErr.Reason))
			return
		}
		WriteError(w, r, http.StatusUnprocessableEntity, "VALIDATION_FAILED", reqErr.Error())
		return
	}
	if strings.Contains(err.Error(), "no matching operation") {
		WriteError(w, r, http.StatusNotFound, "NOT_FOUND", "no such endpoint")
		return
	}
	WriteError(w, r, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
}
