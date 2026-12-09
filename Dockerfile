# syntax=docker/dockerfile:1
#
# DropTrace as a container: the CLI's monitor, plus its read-only web page
# when DT_WEB_PORT is set (docker-compose.yml sets it: HTTPS on 443, with a
# self-signed certificate kept in /data, and a redirect on 80). The program is one
# static file, so
# the image is just that file plus CA certificates (for HTTPS webhooks and the
# public IP check): about 8 MB.
#
# Run it with host networking (see docker-compose.yml), so it sees your real
# router and route rather than Docker's internal network. It runs as the
# container's root, but docker-compose.yml drops every capability except
# NET_RAW and NET_BIND_SERVICE, forbids gaining more, and makes the filesystem
# read-only apart from /data.

# Build on the build machine's own CPU and cross-compile for the target, which
# is much faster than emulating ARM.
# The build image is pinned by digest as well as version, so a rebuild uses
# exactly the same compiler; Dependabot updates the digest. Bump the version
# together with release.yml, ci.yml and install.sh (docs/building.md).
FROM --platform=$BUILDPLATFORM golang:1.27.4-alpine@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS build
RUN apk add --no-cache ca-certificates
WORKDIR /src
COPY . .
ARG TARGETOS TARGETARCH TARGETVARIANT
ARG VERSION=dev
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH GOARM=${TARGETVARIANT#v} \
    go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o /out/droptrace ./cmd/droptrace \
 && mkdir -p /out/data /out/config

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/droptrace /droptrace
COPY LICENSE /LICENSE
COPY --from=build /out/data /data
COPY --from=build /out/config /config

# Logs and report data go to /data (mount a volume there to keep them).
# An optional config file can be mounted at /config/droptrace.conf (the same
# file every DropTrace edition uses), but DT_ environment variables are the
# usual way to set things in Docker. They win over the file.
ENV DT_LOG_DIR=/data \
    DT_CONFIG=/config/droptrace.conf \
    PATH=/
VOLUME /data
EXPOSE 443 80

HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
    CMD ["/droptrace", "healthcheck"]

ENTRYPOINT ["/droptrace"]
CMD ["service"]
