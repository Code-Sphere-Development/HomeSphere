# syntax=docker/dockerfile:1
#
# Smarthome image: core (smarthome) with the built-in plugins (simulator,
# Home Assistant bridge) and the embedded web UI.
#
#   docker buildx build -f deploy/Dockerfile --platform linux/amd64,linux/arm64 .
#
# Build context is the repository root (see .dockerignore). Base images are
# pinned by tag and digest; update both together.

# --- Web UI (architecture independent, built once on the build host) -------
# Node 20: web/package-lock.json was produced with it.
FROM --platform=$BUILDPLATFORM node:20-bookworm-slim@sha256:2cf067cfed83d5ea958367df9f966191a942351a2df77d6f0193e162b5febfc0 AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# --- Go binaries, cross-compiled for the target architecture ---------------
FROM --platform=$BUILDPLATFORM golang:1.27-bookworm@sha256:4fa7c968ba93f1635670522dbb01a2c78150443e1385746924566079f36570ea AS build
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
# go.mod replaces mochi-mqtt with the patched copy in third_party/.
COPY go.mod go.sum ./
COPY third_party/ ./third_party/
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
COPY --from=web /src/web/build ./internal/web/dist/app
# CGO_ENABLED=0: static binaries, and required for no_new_privs in the
# launcher (internal/launcher).
ENV CGO_ENABLED=0
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/smarthome ./cmd/smarthome && \
    GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/plugin-simulator ./cmd/plugin-simulator && \
    GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/plugin-hass ./cmd/plugin-hass
# Plugin tree: the launcher runs a plugin only if its directory, manifest
# and executable belong to root and are writable by nobody else (COPY in
# the runtime stage makes root the owner; the modes are set here).
RUN set -eu; \
    for id in simulator hass; do \
        mkdir -p /out/plugins/$id; \
        cp -R plugins/$id/. /out/plugins/$id/; \
        rm -f /out/plugins/$id/plugin-$id; \
        cp /out/plugin-$id /out/plugins/$id/plugin-$id; \
    done; \
    find /out/plugins -type d -exec chmod 0755 {} +; \
    find /out/plugins -type f -exec chmod 0644 {} +; \
    chmod 0755 /out/plugins/simulator/plugin-simulator /out/plugins/hass/plugin-hass

# --- Runtime ---------------------------------------------------------------
# Debian (not distroless): the entrypoint creates the core user and the
# launcher switches users.
FROM debian:bookworm-slim@sha256:734a72b3d6142a71993b4bc580ca01d8ca687f77a2c422d96a961d3376b179bc
RUN apt-get update && \
    apt-get install -y --no-install-recommends tini ca-certificates tzdata && \
    rm -rf /var/lib/apt/lists/*
COPY --from=build /out/smarthome /usr/local/bin/smarthome
COPY --from=build /out/plugins /opt/smarthome/plugins
COPY --chmod=0755 deploy/entrypoint.sh /usr/local/bin/entrypoint.sh
VOLUME /data
# Listen address of the core (entrypoint.sh) and of the health check below:
# change the port with -e SMARTHOME_LISTEN=:8081 (or 127.0.0.1:8081), not
# with --listen, or the health check probes the wrong port.
ENV SMARTHOME_LISTEN=:8080
EXPOSE 8080
# bash's /dev/tcp instead of curl/wget: no extra package. An address
# without host (or 0.0.0.0) is probed on 127.0.0.1.
HEALTHCHECK --interval=30s --timeout=5s --start-period=60s --start-interval=2s --retries=3 \
    CMD ["bash", "-c", "l=\"${SMARTHOME_LISTEN:-:8080}\"; h=\"${l%:*}\"; case \"$h\" in ''|0.0.0.0) h=127.0.0.1 ;; esac; exec 3<>\"/dev/tcp/$h/${l##*:}\" && printf 'GET /api/v1/ping HTTP/1.0\\r\\nHost: localhost\\r\\n\\r\\n' >&3 && grep -q '\"ok\":true' <&3"]
ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
