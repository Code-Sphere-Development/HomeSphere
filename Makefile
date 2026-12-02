.PHONY: test test-all test-linux build build-all proto proto-ts sdk-ts sdk-ts-test matter matter-test test-matter web web-test lint docker docker-multiarch e2e e2e-ui e2e-install shellcheck

test:
	go test ./...
	cd sdk/go && go test ./...

# Everything that runs without Docker: Go, web, TypeScript SDK and Matter
# plugin unit tests (test stays Go-only; test-matter needs Docker).
test-all: test web-test sdk-ts-test matter-test

# The whole suite on Linux with the race detector, as root in a container
# (so the root-only launcher and isolation tests run too); also runs on
# macOS with Docker. -timeout: go test's default of 10 min per package is
# too short for -race on small machines.
GO_IMAGE := golang:1.27-bookworm

test-linux:
	docker run --rm -v "$(CURDIR)":/src -w /src -v smarthome-gomod:/go/pkg/mod -v smarthome-gocache:/root/.cache/go-build \
		$(GO_IMAGE) sh -c 'go test -tags linux -race -timeout 20m ./... && cd sdk/go && go test -race -timeout 20m ./...'

# The plugin binaries are the manifests' executables, so the Host finds them in dev mode
# (--plugin-dir plugins); they are git-ignored. build is Go only (no Node.js
# needed); the Matter plugin (TypeScript, with the SDK) needs `make matter`,
# build-all builds both. Simulator, Hue and HA-Import live in their own
# repositories (HSP-Simulator, HSP-Philips-Hue, HSP-HA-Import) and come in through
# the marketplace or a second --plugin-dir.
build-all: build matter

build:
	CGO_ENABLED=0 go build -o bin/smarthome ./cmd/smarthome
	CGO_ENABLED=0 go build -o bin/smarthome-supervisor ./cmd/smarthome-supervisor
	CGO_ENABLED=0 go build -o plugins/zigbee/plugin-zigbee ./cmd/plugin-zigbee
	CGO_ENABLED=0 go build -o plugins/sun/plugin-sun ./cmd/plugin-sun
	CGO_ENABLED=0 go build -o bin/fake-z2m ./cmd/fake-z2m

BUF_VERSION := v1.75.0

proto:
	go run github.com/bufbuild/buf/cmd/buf@$(BUF_VERSION) lint
	go run github.com/bufbuild/buf/cmd/buf@$(BUF_VERSION) generate

# TypeScript stubs for the plugin SDK (committed under sdk/typescript/src/gen);
# needs the SDK's devDependencies (ts-proto).
proto-ts:
	cd sdk/typescript && npm ci
	go run github.com/bufbuild/buf/cmd/buf@$(BUF_VERSION) generate --template buf.gen.ts.yaml

# TypeScript plugin SDK (sdk/typescript). The tests start cmd/sdk-testcore as
# the core, so they need Go; the SDK is built first because one test runs a
# plugin from dist/.
sdk-ts:
	cd sdk/typescript && npm ci && npm run build

sdk-ts-test:
	cd sdk/typescript && npm ci && npm run build && npm test

# Matter plugin (plugins-src/matter, TypeScript): bundled with matter.js and
# the SDK into plugins/matter/dist/main.js, the manifest's executable
# (git-ignored). matter-test runs its unit tests (Vitest).
matter: sdk-ts
	cd plugins-src/matter && npm ci && npm run build

matter-test: sdk-ts
	cd plugins-src/matter && npm ci && npm test

# Integration test of the Matter plugin in Docker (deploy/test-matter.Dockerfile):
# virtual matter.js devices and the plugin in one container network
# namespace (mDNS and multicast stay inside it), driven by a Go test core.
test-matter:
	docker build -f deploy/test-matter.Dockerfile -t smarthome-test-matter .
	docker run --rm --sysctl net.ipv6.conf.all.disable_ipv6=0 smarthome-test-matter

# Builds the frontend and stages it for //go:embed (internal/web/dist/app, git-ignored;
# without it the binary serves a placeholder page).
web:
	cd web && npm ci && npm run build
	rm -rf internal/web/dist/app
	cp -R web/build internal/web/dist/app

web-test:
	cd web && npm ci && npm test && npm run check

lint: shellcheck
	go vet ./...

SHELLCHECK_IMAGE := koalaman/shellcheck:v0.11.0@sha256:61862eba1fcf09a484ebcc6feea46f1782532571a34ed51fedf90dd25f925a8d

shellcheck:
	docker run --rm -v "$(CURDIR)":/mnt:ro -w /mnt $(SHELLCHECK_IMAGE) -s sh \
		deploy/install.sh deploy/entrypoint.sh deploy/homesphere e2e/run.sh e2e/install-test.sh e2e/update-test.sh

# Container image (deploy/Dockerfile) for the local architecture, loaded as
# $(IMAGE). docker-multiarch builds both target platforms (to the build
# cache). The published images are built by GitHub Actions
# (.github/workflows/image.yml), not here.
# VERSION is the platform version built in (internal/version).
IMAGE ?= smarthome:dev
VERSION ?= 0.6.0-dev
PLATFORMS := linux/amd64,linux/arm64

docker:
	docker buildx build -f deploy/Dockerfile --build-arg VERSION=$(VERSION) --load -t $(IMAGE) .

docker-multiarch:
	docker buildx build -f deploy/Dockerfile --build-arg VERSION=$(VERSION) --platform $(PLATFORMS) -t $(IMAGE) .

# Acceptance tests (spec 7.11, 7.12) against the image: Playwright
# (e2e-ui) and a fresh installation with install.sh (e2e-install: in
# docker:dind and on an empty Debian with systemd, which downloads Docker).
e2e: docker e2e-ui e2e-install

e2e-ui:
	IMAGE=$(IMAGE) e2e/run.sh

e2e-install:
	IMAGE=$(IMAGE) e2e/install-test.sh
