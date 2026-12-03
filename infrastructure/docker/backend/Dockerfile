# Time Machine control-plane images (roadmap F08, L08). Build from the repo root:
#   docker build -f infrastructure/docker/backend/Dockerfile --target api .
# Targets: api (no Docker access), worker (Docker only through the proxy), dockerproxy.
FROM golang:1.26-bookworm AS build
WORKDIR /src
COPY sdk/ sdk/
COPY backend/go.mod backend/go.sum backend/
WORKDIR /src/backend
RUN go mod download
COPY backend/ /src/backend/
RUN CGO_ENABLED=0 go build -trimpath -o /out/api ./cmd/api \
 && CGO_ENABLED=0 go build -trimpath -o /out/worker ./cmd/worker \
 && CGO_ENABLED=0 go build -trimpath -o /out/dockerproxy ./cmd/dockerproxy

# The API never talks to Docker: no CLI, no socket, non-root (review F-12). git reads the
# allowlisted repository's history (commit import, I07).
FROM debian:bookworm-slim AS api
RUN apt-get update && apt-get install -y --no-install-recommends git ca-certificates  && rm -rf /var/lib/apt/lists/* && useradd --uid 10001 --create-home tm  && mkdir -p /data/artifacts /data/ledger-anchors && chown 10001:10001 /data/artifacts /data/ledger-anchors
COPY --from=build /out/api /usr/local/bin/api
ENV GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=safe.directory GIT_CONFIG_VALUE_0=*
USER 10001
ENTRYPOINT ["/usr/local/bin/api"]

# The worker drives the docker CLI against the proxy (DOCKER_HOST), never the socket. git exports
# historical commits (git archive). The classic builder keeps every build checkable by the proxy.
FROM docker:29-cli AS dockercli
FROM debian:bookworm-slim AS worker
RUN apt-get update && apt-get install -y --no-install-recommends git ca-certificates \
 && rm -rf /var/lib/apt/lists/* && useradd --uid 10001 --create-home tm  && mkdir -p /data/artifacts /data/ledger-anchors && chown 10001:10001 /data/artifacts /data/ledger-anchors
COPY --from=dockercli /usr/local/bin/docker /usr/local/bin/docker
COPY --from=build /out/worker /usr/local/bin/worker
ENV DOCKER_BUILDKIT=0 GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=safe.directory GIT_CONFIG_VALUE_0=*
USER 10001
ENTRYPOINT ["/usr/local/bin/worker"]

# The only process with the Docker socket; it forwards an allowlist (internal/dockerproxy).
FROM debian:bookworm-slim AS dockerproxy
COPY --from=build /out/dockerproxy /usr/local/bin/dockerproxy
ENTRYPOINT ["/usr/local/bin/dockerproxy"]
