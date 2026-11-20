.PHONY: test test-linux build proto web web-test lint

test:
	go test ./...

# Linux-only tests (plugin isolation) as root in a container; also runs on macOS with Docker.
GO_IMAGE := golang:1.27-bookworm

test-linux:
	docker run --rm -v "$(CURDIR)":/src -w /src -v smarthome-gomod:/go/pkg/mod -v smarthome-gocache:/root/.cache/go-build \
		$(GO_IMAGE) go test -tags linux -race ./internal/launcher/... ./internal/plugins/... ./internal/secrets/... ./cmd/...

# The plugin binaries are the manifests' executables, so the Host finds them in dev mode
# (--plugin-dir plugins); they are git-ignored.
build:
	CGO_ENABLED=0 go build -o bin/smarthome ./cmd/smarthome
	CGO_ENABLED=0 go build -o plugins/simulator/plugin-simulator ./cmd/plugin-simulator
	CGO_ENABLED=0 go build -o plugins/hass/plugin-hass ./cmd/plugin-hass

BUF_VERSION := v1.75.0

proto:
	go run github.com/bufbuild/buf/cmd/buf@$(BUF_VERSION) lint
	go run github.com/bufbuild/buf/cmd/buf@$(BUF_VERSION) generate

# Builds the frontend and stages it for //go:embed (internal/web/dist/app, git-ignored;
# without it the binary serves a placeholder page).
web:
	cd web && npm ci && npm run build
	rm -rf internal/web/dist/app
	cp -R web/build internal/web/dist/app

web-test:
	cd web && npm ci && npm test && npm run check

lint:
	go vet ./...
