.PHONY: test test-linux build proto web lint

test:
	go test ./...

# Linux-only tests (plugin isolation) as root in a container; also runs on macOS with Docker.
GO_IMAGE := golang:1.27-bookworm

test-linux:
	docker run --rm -v "$(CURDIR)":/src -w /src -v smarthome-gomod:/go/pkg/mod -v smarthome-gocache:/root/.cache/go-build \
		$(GO_IMAGE) go test -tags linux -race ./internal/launcher/... ./internal/plugins/... ./internal/secrets/... ./cmd/...

# The simulator binary is the manifest's executable, so the Host finds it in dev mode
# (--plugin-dir plugins); it is git-ignored.
build:
	CGO_ENABLED=0 go build -o bin/smarthome ./cmd/smarthome
	CGO_ENABLED=0 go build -o plugins/simulator/plugin-simulator ./cmd/plugin-simulator

BUF_VERSION := v1.75.0

proto:
	go run github.com/bufbuild/buf/cmd/buf@$(BUF_VERSION) lint
	go run github.com/bufbuild/buf/cmd/buf@$(BUF_VERSION) generate

web:
	cd web && npm ci && npm run build

lint:
	go vet ./...
