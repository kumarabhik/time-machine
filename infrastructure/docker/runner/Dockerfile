# Trusted HTTP runner image (roadmap R01). The binary is cross-compiled on the host by
# scripts/build_images.sh (stdlib only, no network needed) and copied into the context.
FROM busybox:1.37-musl
COPY runner /usr/local/bin/runner
USER 65534:65534
ENTRYPOINT ["/usr/local/bin/runner"]
CMD ["serve"]
