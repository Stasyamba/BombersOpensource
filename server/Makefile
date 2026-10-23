GO ?= go
LINTER ?= golangci-lint
VERSION ?= dev

BINARY := bin/playable
TESTCOUNT := $(GO) run ./tools/testcount

.PHONY: all build test integration lint bench fmt clean

all: build

build:
	mkdir -p bin
	$(GO) build -trimpath -ldflags "-X main.buildVersion=$(VERSION)" -o $(BINARY) ./cmd/playable

test:
	$(TESTCOUNT) -kind test -go "$(GO)" -- test -json ./...

integration:
	$(TESTCOUNT) -kind integration -go "$(GO)" -- test -json -tags=integration ./...

lint:
	$(LINTER) run ./...

bench:
	$(TESTCOUNT) -kind benchmark -go "$(GO)" -benchmark-packages "./..." -- test -json -run '^$$' -bench . -benchmem ./...

fmt:
	gofmt -w cmd internal

clean:
	rm -rf bin
