GO      ?= go
BIN     ?= bin/bh

.PHONY: build test vet fmt check install clean docs docs-export

build:
	$(GO) build -trimpath -ldflags "-s -w" -o $(BIN) ./cmd/bh

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...

fmt:
	gofmt -l -w .

check: vet test

install:
	$(GO) install ./cmd/bh

docs:
	$(GO) run ./cmd/docs

docs-export:
	rm -rf _site
	$(GO) run ./cmd/docs -export _site

clean:
	rm -rf bin _site
