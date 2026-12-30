# distroless/static ships CA certificates, tzdata and /tmp. mtpm runs no external
# program, except a browser for `mtpm ui`, and needs no home directory or credential store. With a read-only root
# filesystem, mount a writable volume on /tmp (or point TMPDIR at one).
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
ARG TARGETARCH
ARG VERSION
ARG REVISION
LABEL org.opencontainers.image.title="MotorTown Mod Federation server installer" \
      org.opencontainers.image.source="https://github.com/rafal-zelek/motortown-mod-federation" \
      org.opencontainers.image.licenses="MIT" \
      org.opencontainers.image.version="$VERSION" \
      org.opencontainers.image.revision="$REVISION"
COPY --chmod=0555 mtpm-${TARGETARCH} /usr/local/bin/mtpm
COPY --chmod=0444 LICENSE /usr/share/doc/mtpm/LICENSE
WORKDIR /work
ENTRYPOINT ["/usr/local/bin/mtpm"]
CMD ["--help"]
