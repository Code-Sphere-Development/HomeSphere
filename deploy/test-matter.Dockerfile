# syntax=docker/dockerfile:1
#
# Integration test of the Matter plugin (make test-matter): the built plugin
# (plugins/matter/dist/main.js) and the virtual matter.js devices run in one
# container, so commissioning, mDNS and multicast stay inside its network
# namespace and do not depend on the host network. The Go test core
# (internal/matterit, build tag matterit) drives the plugin.
#
#   docker build -f deploy/test-matter.Dockerfile -t smarthome-test-matter .
#   docker run --rm --sysctl net.ipv6.conf.all.disable_ipv6=0 smarthome-test-matter
#
# Base images: the same tags and digests as deploy/Dockerfile.

# --- Plugin, SDK and virtual devices ----------------------------------------
FROM node:25-bookworm-slim@sha256:81db02c4b671288a03915da9534dbd54f96d0e7c24d80ccc54f5b36b2e684370 AS matter
WORKDIR /src
COPY sdk/typescript/package.json sdk/typescript/package-lock.json sdk/typescript/
RUN --mount=type=cache,target=/root/.npm cd sdk/typescript && npm ci --no-audit --no-fund
COPY sdk/typescript/ sdk/typescript/
RUN cd sdk/typescript && npm run build
COPY plugins-src/matter/package.json plugins-src/matter/package-lock.json plugins-src/matter/
RUN --mount=type=cache,target=/root/.npm cd plugins-src/matter && npm ci --no-audit --no-fund
COPY plugins-src/matter/ plugins-src/matter/
RUN cd plugins-src/matter && npm test && npm run build && npm run build:test

# --- Go test core ------------------------------------------------------------
FROM golang:1.27-bookworm@sha256:4fa7c968ba93f1635670522dbb01a2c78150443e1385746924566079f36570ea
WORKDIR /src
COPY go.mod go.sum ./
COPY third_party/ ./third_party/
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
COPY --from=matter /usr/local/bin/node /usr/local/bin/node
COPY --from=matter /src/sdk/typescript/ ./sdk/typescript/
COPY --from=matter /src/plugins-src/matter/ ./plugins-src/matter/
COPY --from=matter /src/plugins/matter/dist/ ./plugins/matter/dist/
RUN go vet -tags matterit ./internal/matterit/ && go test -tags matterit -c -o /usr/local/bin/matterit.test ./internal/matterit/
WORKDIR /src/internal/matterit
CMD ["/usr/local/bin/matterit.test", "-test.v", "-test.count=1", "-test.timeout=10m"]
