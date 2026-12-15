# syntax=docker/dockerfile:1
#
# HomeSphere image: core (smarthome) with the built-in plugins (Zigbee with
# Zigbee2MQTT, Matter), go2rtc for camera live video and the embedded web
# UI. Simulator, Hue and HA-Import are not built in: they live in their own
# repositories and are installed through the marketplace.
#
#   docker buildx build -f deploy/Dockerfile --platform linux/amd64,linux/arm64 .
#
# The published images are built from this file by GitHub Actions
# (.github/workflows/image.yml) and pushed to ghcr.io; servers pull them
# (deploy/homesphere). The workflow runs QEMU only for the arm64 stages that
# execute commands in the target architecture (zigbee2mqtt, runtime); Go, the
# web UI and the Matter plugin cross-compile on the build host.
#
# Build context is the repository root (see .dockerignore). Base images are
# pinned by tag and digest; update both together.

# The Node.js version of the node:22 image below (stage zigbee2mqtt): its
# LICENSE, which the image leaves out, is shipped from the matching tag.
# Update with the image digest (and NODE_LICENSE_SHA256 in the runtime
# stage); the build fails if they disagree.
ARG NODE_VERSION=22.24.0

# --- Web UI (architecture independent, built once on the build host) -------
# Node 22: SvelteKit 3 needs Node 22.17 or newer (same image as the matter stage).
FROM --platform=$BUILDPLATFORM node:22-bookworm-slim@sha256:bb1bfa8eeb0ecbb463fc52f1b689d147b73f53cc57ab6cf0d22eb27504e27070 AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# --- Matter plugin (architecture independent, built once on the build host) -
# plugins-src/matter bundled with matter.js and the plugin SDK into one file,
# plugins/matter/dist/main.js (pure JavaScript; the bundler esbuild runs on
# the build host only). Same Node image as the runtime below.
FROM --platform=$BUILDPLATFORM node:22-bookworm-slim@sha256:bb1bfa8eeb0ecbb463fc52f1b689d147b73f53cc57ab6cf0d22eb27504e27070 AS matter
WORKDIR /src
COPY sdk/typescript/package.json sdk/typescript/package-lock.json sdk/typescript/
RUN --mount=type=cache,target=/root/.npm cd sdk/typescript && npm ci --no-audit --no-fund
COPY sdk/typescript/ sdk/typescript/
RUN cd sdk/typescript && npm run build
COPY plugins-src/matter/package.json plugins-src/matter/package-lock.json plugins-src/matter/
RUN --mount=type=cache,target=/root/.npm cd plugins-src/matter && npm ci --no-audit --no-fund
COPY plugins-src/matter/ plugins-src/matter/
RUN cd plugins-src/matter && npm run build

# --- Go binaries, cross-compiled for the target architecture ---------------
FROM --platform=$BUILDPLATFORM golang:1.27-bookworm@sha256:d4287285014a0f2664e06158c254c19ac707abbdc2120e66cf6a5b6b6d29ed8f AS build
ARG TARGETOS
ARG TARGETARCH
# Platform version (internal/version; compared with min_platform of
# marketplace packages): make docker passes VERSION.
ARG VERSION=0.6.0-dev
WORKDIR /src
# go.mod replaces mochi-mqtt with the patched copy in third_party/ and the
# Go plugin SDK with sdk/go/.
COPY go.mod go.sum ./
COPY third_party/ ./third_party/
COPY sdk/go/ ./sdk/go/
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
COPY --from=web /src/web/build ./internal/web/dist/app
COPY --from=matter /src/plugins/matter/dist ./plugins/matter/dist
# CGO_ENABLED=0: static binaries, and required for no_new_privs in the
# launcher (internal/launcher).
ENV CGO_ENABLED=0
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w -X smarthome/internal/version.Version=${VERSION}" -o /out/smarthome ./cmd/smarthome && \
    GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/plugin-zigbee ./cmd/plugin-zigbee && \
    GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/plugin-sun ./cmd/plugin-sun && \
    GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/smarthome-supervisor ./cmd/smarthome-supervisor
# Plugin tree: the launcher runs a plugin only if its directory, manifest
# and executable belong to root and are writable by nobody else (COPY in
# the runtime stage makes root the owner; the modes are set here).
RUN set -eu; \
    for id in zigbee sun; do \
        mkdir -p /out/plugins/$id; \
        cp -R plugins/$id/. /out/plugins/$id/; \
        rm -f /out/plugins/$id/plugin-$id; \
        cp /out/plugin-$id /out/plugins/$id/plugin-$id; \
    done; \
    mkdir -p /out/plugins/matter; \
    cp -R plugins/matter/. /out/plugins/matter/; \
    test -f /out/plugins/matter/dist/main.js; \
    find /out/plugins -type d -exec chmod 0755 {} +; \
    find /out/plugins -type f -exec chmod 0644 {} +; \
    chmod 0755 /out/plugins/zigbee/plugin-zigbee /out/plugins/sun/plugin-sun

# --- go2rtc (camera live video, downloaded for the target architecture) ----
# The upstream release binary (static, MIT), verified by SHA-256 per
# architecture. The core starts it on demand bound to 127.0.0.1
# (internal/stream). Update GO2RTC_VERSION, both checksums and
# GO2RTC_LICENSE_SHA256 (runtime stage) together (current stable, at least
# two weeks old); see THIRD_PARTY.md.
FROM --platform=$BUILDPLATFORM debian:bookworm-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e AS go2rtc
ARG TARGETARCH
ARG GO2RTC_VERSION=1.9.15
ARG GO2RTC_SHA256_AMD64=20b46c6910734cb05ecefb234066f36868ff19b42ba1418a7a32e13a3e035712
ARG GO2RTC_SHA256_ARM64=af416f22b21a24ab83b8d78642190b4932ae695b4e386853f11d1b0319781763
ADD https://github.com/AlexxIT/go2rtc/releases/download/v${GO2RTC_VERSION}/go2rtc_linux_${TARGETARCH} /tmp/go2rtc
RUN set -eu; \
    case "$TARGETARCH" in \
        amd64) sum="$GO2RTC_SHA256_AMD64" ;; \
        arm64) sum="$GO2RTC_SHA256_ARM64" ;; \
        *) echo "go2rtc: no checksum for $TARGETARCH" >&2; exit 1 ;; \
    esac; \
    echo "$sum  /tmp/go2rtc" | sha256sum -c -; \
    mkdir -p /out && install -m 0755 /tmp/go2rtc /out/go2rtc

# --- Zigbee2MQTT + Node.js (built per target architecture) -----------------
# Zigbee2MQTT is built from its tagged source with the lockfile it ships
# (pnpm: pnpm-lock.yaml; the version of pnpm is the one in its package.json).
# The release tarball is verified by checksum. serialport comes with
# prebuilt binaries for linux/amd64 and linux/arm64 (no compiler needed); the
# native build of the optional unix-dgram is skipped (--no-optional).
# Update ZIGBEE2MQTT_VERSION and ZIGBEE2MQTT_SHA256 together (current stable,
# at least two weeks old); see THIRD_PARTY.md.
FROM node:22-bookworm-slim@sha256:bb1bfa8eeb0ecbb463fc52f1b689d147b73f53cc57ab6cf0d22eb27504e27070 AS zigbee2mqtt
ARG ZIGBEE2MQTT_VERSION=2.14.3
ARG ZIGBEE2MQTT_SHA256=98eca6524601e67b568d6d14650e87eae71ced8a46ae1bfb7f4c42cf2c953dfc
ARG NODE_VERSION
ADD --checksum=sha256:${ZIGBEE2MQTT_SHA256} https://github.com/Koenkk/zigbee2mqtt/archive/refs/tags/${ZIGBEE2MQTT_VERSION}.tar.gz /tmp/z2m.tar.gz
RUN --mount=type=cache,target=/root/.npm --mount=type=cache,id=pnpm-store,target=/tmp/pnpm-store \
    set -eu; \
    test "$(node -v)" = "v${NODE_VERSION}"; \
    mkdir /build && tar -xzf /tmp/z2m.tar.gz --strip-components=1 -C /build; \
    cd /build; \
    npm install -g --no-audit --no-fund "$(node -p "require('./package.json').packageManager")"; \
    export CI=true; \
    pnpm config set store-dir /tmp/pnpm-store; \
    pnpm install --frozen-lockfile; \
    pnpm run build; \
    rm -rf node_modules; \
    pnpm install --frozen-lockfile --prod --no-optional; \
    mkdir -p /opt/zigbee2mqtt; \
    cp -R node_modules dist package.json LICENSE index.js /opt/zigbee2mqtt/; \
    chmod -R go-w /opt/zigbee2mqtt

# --- Runtime ---------------------------------------------------------------
# Debian (not distroless): the entrypoint creates the core user and the
# launcher switches users.
FROM debian:bookworm-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e
RUN apt-get update && \
    apt-get install -y --no-install-recommends tini ca-certificates tzdata && \
    rm -rf /var/lib/apt/lists/*
# Node.js (for Zigbee2MQTT and the Matter plugin) and Zigbee2MQTT: root-owned
# and not writable by others; the launcher trust-checks node and every
# directory above it, and the plugin script (plugins/matter/dist/main.js).
COPY --from=zigbee2mqtt /usr/local/bin/node /usr/local/bin/node
COPY --from=zigbee2mqtt /opt/zigbee2mqtt /opt/zigbee2mqtt
COPY --from=build /out/smarthome /usr/local/bin/smarthome
# App supervisor (own compose service, same image; see deploy/compose.yaml).
COPY --from=build /out/smarthome-supervisor /usr/local/bin/smarthome-supervisor
# go2rtc: root-owned, not writable by others.
COPY --from=go2rtc --chmod=0755 /out/go2rtc /usr/local/bin/go2rtc
COPY --from=build /out/plugins /opt/smarthome/plugins
COPY --chmod=0755 deploy/entrypoint.sh /usr/local/bin/entrypoint.sh
# License notices of the shipped third-party software (THIRD_PARTY.md: with
# the source of Zigbee2MQTT, GPL-3.0 §6) and the license texts.
ARG NODE_VERSION
ARG NODE_LICENSE_SHA256=c738ae413cf561f174e34f6961f8ca458aae2369a73640dda6234c629b98bcc4
COPY --chmod=0644 THIRD_PARTY.md /usr/share/doc/smarthome/THIRD_PARTY.md
COPY --chmod=0644 third_party/mochi-mqtt/LICENSE.md /usr/share/doc/smarthome/LICENSE.mochi-mqtt.md
ADD --chmod=0644 --checksum=sha256:${NODE_LICENSE_SHA256} https://raw.githubusercontent.com/nodejs/node/v${NODE_VERSION}/LICENSE /usr/share/doc/smarthome/LICENSE.nodejs
ARG GO2RTC_VERSION=1.9.15
ARG GO2RTC_LICENSE_SHA256=b0dcf4855af5a72b4dfbd9117c207b330f4cc35658576a0b5351d6e2becac546
ADD --chmod=0644 --checksum=sha256:${GO2RTC_LICENSE_SHA256} https://raw.githubusercontent.com/AlexxIT/go2rtc/v${GO2RTC_VERSION}/LICENSE /usr/share/doc/smarthome/LICENSE.go2rtc
RUN ln -s /opt/zigbee2mqtt/LICENSE /usr/share/doc/smarthome/LICENSE.zigbee2mqtt
VOLUME /data
# Listen address of the core (entrypoint.sh) and of the health check below:
# change the port with -e SMARTHOME_LISTEN=:8081 (or 127.0.0.1:8081), not
# with --listen, or the health check probes the wrong port.
ENV SMARTHOME_LISTEN=:8080
EXPOSE 8080
# bash's /dev/tcp instead of curl/wget: no extra package. An address
# without host (or 0.0.0.0) is probed on 127.0.0.1.
HEALTHCHECK --interval=30s --timeout=5s --start-period=300s --start-interval=2s --retries=3 \
    CMD ["bash", "-c", "l=\"${SMARTHOME_LISTEN:-:8080}\"; h=\"${l%:*}\"; case \"$h\" in ''|0.0.0.0) h=127.0.0.1 ;; esac; exec 3<>\"/dev/tcp/$h/${l##*:}\" && printf 'GET /api/v1/ping HTTP/1.0\\r\\nHost: localhost\\r\\n\\r\\n' >&3 && grep -q '\"ok\":true' <&3"]
ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
