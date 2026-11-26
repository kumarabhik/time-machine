package dockerproxy

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
)

// maxCheckedBody bounds the JSON bodies the proxy reads to check (create, exec).
const maxCheckedBody = 1 << 20

// Handler forwards allowed requests to the Docker daemon at socketPath.
func Handler(socketPath string, log *slog.Logger) http.Handler {
	upstream := &url.URL{Scheme: "http", Host: "docker"}
	rp := httputil.NewSingleHostReverseProxy(upstream)
	rp.Transport = &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socketPath)
		},
	}
	rp.FlushInterval = -1 // stream logs, stats and attach output immediately
	return Filter(rp, log)
}

// Filter applies the policy in front of next (exported for tests with a fake daemon).
func Filter(next http.Handler, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		deny := func(msg string) {
			log.Warn("docker request refused", "method", r.Method, "path", r.URL.Path, "reason", msg)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]string{"message": msg})
		}
		if !routeAllowed(r.Method, r.URL.Path) {
			deny("time machine docker proxy: " + r.Method + " " + r.URL.Path + " is not allowed")
			return
		}
		p := trimVersion(r.URL.Path)
		var check func([]byte) error
		switch {
		case r.Method == http.MethodPost && p == "/containers/create":
			check = checkCreate
		case r.Method == http.MethodPost && len(p) > len("/exec") && p[len(p)-5:] == "/exec":
			check = checkExec
		case r.Method == http.MethodPost && p == "/build":
			if err := checkBuild(r.URL.Query()); err != nil {
				deny(err.Error())
				return
			}
		}
		if check != nil {
			b, err := io.ReadAll(io.LimitReader(r.Body, maxCheckedBody+1))
			if err != nil || len(b) > maxCheckedBody {
				deny("time machine docker proxy: request body unreadable or too large")
				return
			}
			if err := check(b); err != nil {
				deny(err.Error())
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(b))
			r.ContentLength = int64(len(b))
		}
		next.ServeHTTP(w, r)
	})
}
