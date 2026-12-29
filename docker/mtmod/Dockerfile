FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
ARG TARGETARCH
ARG VERSION
ARG REVISION
LABEL org.opencontainers.image.title="MotorTown Mod Federation creator CLI" \
      org.opencontainers.image.source="https://github.com/rafal-zelek/motortown-mod-federation" \
      org.opencontainers.image.licenses="MIT" \
      org.opencontainers.image.version="$VERSION" \
      org.opencontainers.image.revision="$REVISION"
COPY --chmod=0555 mtmod-${TARGETARCH} /usr/local/bin/mtmod
COPY --chmod=0444 LICENSE /usr/share/doc/mtmod/LICENSE
WORKDIR /work
ENTRYPOINT ["/usr/local/bin/mtmod"]
CMD ["--help"]
