package httpapi

import (
	"context"
	"errors"
	"math"
	"net/http"
	"time"

	"timemachine/backend/internal/api/gen"
	"timemachine/backend/internal/auth"
	"timemachine/backend/internal/demo"
)

// DemoSessionCookie holds a guest's demo session ID (DEC-063).
const DemoSessionCookie = "tm_demo_session"

// demoSessionMaxAge bounds how long a browser keeps its session cookie.
const demoSessionMaxAge = 7 * 24 * time.Hour

type sessionKey struct{}

// demoSession returns the guest's session ID, or "" for any other caller.
func demoSession(ctx context.Context) string {
	s, _ := ctx.Value(sessionKey{}).(string)
	return s
}

func isGuest(ctx context.Context) bool {
	p, ok := auth.FromContext(ctx)
	return ok && p.Kind == auth.KindGuest
}

func (s *Server) sessionCookie(id string) *http.Cookie {
	return &http.Cookie{Name: DemoSessionCookie, Value: id, Path: BasePath, MaxAge: int(demoSessionMaxAge.Seconds()),
		HttpOnly: true, Secure: s.CookieSecure, SameSite: http.SameSiteStrictMode}
}

// withDemoSession runs after authentication. A guest is refused (401) unless the demo service is
// configured and guest mode is on; otherwise it gets its session from the cookie, or a new
// server-issued one with a Set-Cookie. Other callers pass through unchanged.
func (s *Server) withDemoSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isGuest(r.Context()) {
			next.ServeHTTP(w, r)
			return
		}
		if s.Demo == nil || !s.Demo.Config.GuestMode {
			WriteError(w, r, http.StatusUnauthorized, "GUEST_MODE_OFF", "guest access is not enabled")
			return
		}
		var cookie string
		if c, err := r.Cookie(DemoSessionCookie); err == nil {
			cookie = c.Value
		}
		id, created, err := s.Demo.Session(r.Context(), cookie)
		if err != nil {
			WriteError(w, r, http.StatusInternalServerError, "INTERNAL", "internal error")
			return
		}
		if created {
			http.SetCookie(w, s.sessionCookie(id))
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), sessionKey{}, id)))
	})
}

// GetDemoStatus reports the demo's mode, limits and kill switch for the caller (DEC-063).
func (s *Server) GetDemoStatus(ctx context.Context, _ gen.GetDemoStatusRequestObject) (gen.GetDemoStatusResponseObject, error) {
	if s.Demo == nil {
		return nil, ErrNotImplemented
	}
	st, err := s.Demo.Status(ctx, demoSession(ctx), isGuest(ctx))
	if err != nil {
		return nil, err
	}
	return gen.GetDemoStatus200JSONResponse{
		Mode: gen.DemoStatusMode(st.Mode), Guest: st.Guest, KillSwitch: st.KillSwitch,
		RunsPerHour: st.RunsPerHour, RunsLeftThisHour: st.RunsLeft, ActiveRuns: st.ActiveRuns, MaxActiveRuns: st.MaxActiveRuns,
	}, nil
}

// resetDemoSession204 is the 204 that also sets the new session's cookie.
type resetDemoSession204 struct{ cookie *http.Cookie }

func (r resetDemoSession204) VisitResetDemoSessionResponse(w http.ResponseWriter) error {
	http.SetCookie(w, r.cookie)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// ResetDemoSession starts a new session for this browser; nothing is deleted (DEC-063).
func (s *Server) ResetDemoSession(ctx context.Context, _ gen.ResetDemoSessionRequestObject) (gen.ResetDemoSessionResponseObject, error) {
	if !isGuest(ctx) {
		return gen.ResetDemoSession403JSONResponse{ForbiddenJSONResponse: gen.ForbiddenJSONResponse(
			errBody(ctx, "GUEST_ONLY", "only a guest session can be reset"))}, nil
	}
	fresh, err := s.Demo.Reset(ctx, demoSession(ctx))
	switch {
	case errors.Is(err, demo.ErrActiveRun):
		return gen.ResetDemoSession409JSONResponse{ConflictJSONResponse: gen.ConflictJSONResponse(
			errBody(ctx, "ACTIVE_INVESTIGATION", "wait for this session's investigation to finish, or cancel it, before a reset"))}, nil
	case errors.Is(err, demo.ErrUnknownSession):
		return gen.ResetDemoSession409JSONResponse{ConflictJSONResponse: gen.ConflictJSONResponse(
			errBody(ctx, "UNKNOWN_SESSION", "this session was already reset"))}, nil
	case err != nil:
		return nil, err
	}
	return resetDemoSession204{cookie: s.sessionCookie(fresh)}, nil
}

// guestMayAct refuses a guest acting on an investigation its session did not start. It returns
// the error body for a 403, or nil when the caller may act.
func (s *Server) guestMayAct(ctx context.Context, investigationID string) (*gen.Error, error) {
	if !isGuest(ctx) {
		return nil, nil
	}
	ok, err := s.Demo.Owns(ctx, demoSession(ctx), investigationID)
	if err != nil || ok {
		return nil, err
	}
	b := errBody(ctx, "NOT_YOUR_INVESTIGATION", "a guest may change only the investigations its own session started")
	return &b, nil
}

// startRefusal maps a refused guest-demo start to its response, or returns nil when err is not one.
func startRefusal(ctx context.Context, err error) gen.StartInvestigationResponseObject {
	var le *demo.LimitError
	switch {
	case errors.Is(err, demo.ErrPaused):
		return gen.StartInvestigation503JSONResponse{DemoPausedJSONResponse: gen.DemoPausedJSONResponse(
			errBody(ctx, "DEMO_PAUSED", "the demo is paused; no new investigation starts"))}
	case errors.Is(err, demo.ErrGuestReplayOnly):
		return gen.StartInvestigation403JSONResponse{ForbiddenJSONResponse: gen.ForbiddenJSONResponse(
			errBody(ctx, "GUEST_REPLAY_ONLY", "guests run in replay mode only"))}
	case errors.Is(err, demo.ErrGuestModeOff):
		return gen.StartInvestigation403JSONResponse{ForbiddenJSONResponse: gen.ForbiddenJSONResponse(
			errBody(ctx, "GUEST_MODE_OFF", "guest access is not enabled"))}
	case errors.Is(err, demo.ErrUnknownSession):
		return gen.StartInvestigation403JSONResponse{ForbiddenJSONResponse: gen.ForbiddenJSONResponse(
			errBody(ctx, "UNKNOWN_SESSION", "this session was reset; reload the page"))}
	case errors.As(err, &le):
		secs := max(int(math.Ceil(le.RetryAfter.Seconds())), 1)
		return gen.StartInvestigation429JSONResponse{RateLimitedJSONResponse: gen.RateLimitedJSONResponse{
			Body: errBody(ctx, le.Code, le.Message), Headers: gen.RateLimitedResponseHeaders{RetryAfter: &secs}}}
	}
	return nil
}
