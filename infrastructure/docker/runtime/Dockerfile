# Trusted runtime base for every sandboxed application image (design doc §30, §32.4).
# The static C++ warden is PID 1; the app binary is added on top by the trusted build recipe.
FROM tm-warden AS warden

FROM busybox:1.37-musl
COPY --from=warden /src/build/warden /usr/local/bin/warden
