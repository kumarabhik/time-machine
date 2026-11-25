# Chaos image: the static warden as PID 1 on a tiny busybox userland (roadmap X02, design doc §32.10).
# Requires the tm-warden image: docker build -t tm-warden warden/
FROM tm-warden AS warden

FROM busybox:1.37-musl
COPY --from=warden /src/build/warden /usr/local/bin/warden
USER 65534:65534
ENTRYPOINT ["/usr/local/bin/warden"]
