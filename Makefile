.PHONY: test build proto web lint

test:
	go test ./...

build:
	CGO_ENABLED=0 go build -o bin/smarthome ./cmd/smarthome

BUF_VERSION := v1.75.0

proto:
	go run github.com/bufbuild/buf/cmd/buf@$(BUF_VERSION) lint
	go run github.com/bufbuild/buf/cmd/buf@$(BUF_VERSION) generate

web:
	cd web && npm ci && npm run build

lint:
	go vet ./...
