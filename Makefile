.PHONY: run build test test-race vet build-editor test-editor

run:
	go run ./cmd/mobiki -config config.example.json

build:
	go build -o bin/mobiki ./cmd/mobiki

test:
	go test ./...
	npm test

test-race:
	go test -race ./internal/storage/... ./internal/index/... ./internal/auth/... ./internal/wiki/... ./web/...

vet:
	go vet ./...

build-editor:
	npm run build:editor

test-editor:
	npm test
