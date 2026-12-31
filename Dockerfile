# syntax=docker/dockerfile:1
#
# DropTrace as a container: the CLI's monitor, plus its read-only web page
# when DT_WEB_PORT is set (docker-compose.yml sets it: HTTPS on 443, with a
# self-signed certificate kept in /data, and a redirect on 80). The program is
# one static file, so the image is just that file plus CA certificates (for
# HTTPS webhooks and the public IP check): about 8 MB.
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
# together with build-release.yml, ci.yml and install.sh (docs/building.md).
FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
RUN apk add --no-cache ca-certificates
WORKDIR /src
COPY . .
ARG TARGETOS TARGETARCH TARGETVARIANT
ARG VERSION=dev
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH GOARM=${TARGETVARIANT#v} \
    go build -trimpath -ldflags "-s -w -X main.version=$VERSION -X main.packaging=docker" -o /out/droptrace ./cmd/droptrace \
 && mkdir -p /out/data /out/config /out/tmp

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/droptrace /droptrace
COPY LICENSE NOTICE /
COPY --from=build /out/data /data
COPY --from=build /out/config /config
# /tmp is a tmpfs (docker-compose.yml). Docker gives it the mode of the image's
# own /tmp, so the image has one that anyone can write to, as usual: without
# it a restarted container's /tmp is root's alone, and the container run as
# another user can't make its requests folder or its exports there.
COPY --from=build --chmod=1777 /out/tmp /tmp

# The build above marks this as the Docker image (main.packaging), which uses
# the same profile layout as every DropTrace edition under two roots: each
# profile's logs and report data in /data/<profile>/ (mount a volume at /data
# to keep them), and its optional config files in /config/profiles/<profile>/
# (mounted read-only). DT_PROFILE picks the profile; without it, "default".
# DT_ environment variables are the usual way to set things, and win over the
# files.
ENV PATH=/
VOLUME /data
EXPOSE 443 80

HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
    CMD ["/droptrace", "healthcheck"]

ENTRYPOINT ["/droptrace"]
CMD ["service"]
