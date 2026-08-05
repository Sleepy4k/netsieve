# NetSieve build and verification entry points.
#
# Every target keeps the Go build cache inside the repository so the tree stays
# self-contained and CI caching is a single directory.

BINARY      := netsieve
PACKAGE     := ./cmd/netsieve
VERSION     ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT      ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
BUILD_DATE  ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS     := -s -w \
	-X netsieve/pkg/version.Version=$(VERSION) \
	-X netsieve/pkg/version.Commit=$(COMMIT) \
	-X netsieve/pkg/version.BuildDate=$(BUILD_DATE)

export GOCACHE := $(CURDIR)/.cache/go-build

# Platforms exercised by `make cross`. NetSieve redirects system DNS only on
# linux, darwin, and windows; other targets build against the unsupported stub.
PLATFORMS := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64

.PHONY: all build test race vet lint tidy-check fmt cross clean verify

all: verify build

build:
	go build -buildvcs=false -trimpath -ldflags '$(LDFLAGS)' -o $(BINARY) $(PACKAGE)

test:
	go test ./...

race:
	go test -race ./...

vet:
	go vet ./...

lint:
	@command -v golangci-lint >/dev/null 2>&1 \
		|| { echo "golangci-lint not installed; see https://golangci-lint.run"; exit 1; }
	golangci-lint run

fmt:
	gofmt -w .

tidy-check:
	go mod tidy -diff

cross:
	@set -e; for platform in $(PLATFORMS); do \
		echo "  build $$platform"; \
		GOOS=$${platform%/*} GOARCH=$${platform#*/} \
			go build -buildvcs=false -trimpath -o /dev/null $(PACKAGE); \
	done

verify: vet test race tidy-check cross

clean:
	rm -f $(BINARY)
	go clean -cache -testcache
