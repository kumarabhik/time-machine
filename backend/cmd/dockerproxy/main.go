// Command dockerproxy is the restricted Docker socket proxy (review F-12, roadmap L08). It is the
// only container that mounts the Docker socket; the worker reaches it over a private network.
package main

import (
	"log/slog"
	"net/http"
	"os"
	"time"

	"timemachine/backend/internal/dockerproxy"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	addr, sock := env("TM_PROXY_ADDR", ":2375"), env("TM_DOCKER_SOCKET", "/var/run/docker.sock")
	srv := &http.Server{Addr: addr, Handler: dockerproxy.Handler(sock, log), ReadHeaderTimeout: 10 * time.Second}
	log.Info("docker proxy listening", "addr", addr, "socket", sock)
	if err := srv.ListenAndServe(); err != nil {
		log.Error("docker proxy stopped", "error", err)
		os.Exit(1)
	}
}

func env(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}
