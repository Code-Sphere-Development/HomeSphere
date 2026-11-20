.PHONY: test build proto web lint

test:
	go test ./...

build:
	CGO_ENABLED=0 go build -o bin/smarthome ./cmd/smarthome

proto:
	buf generate

web:
	cd web && npm ci && npm run build

lint:
	go vet ./...
