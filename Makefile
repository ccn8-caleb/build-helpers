GO      ?= go
BIN     ?= bin/ci
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

.PHONY: build test vet fmt check install clean docs

build:
	$(GO) build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o $(BIN) ./cmd/ci

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...

fmt:
	gofmt -l -w .

check: vet test

install:
	$(GO) install ./cmd/ci

docs:
	$(GO) run ./cmd/docs

clean:
	rm -rf bin
