VERSION ?= 0.1.0
LDFLAGS := -s -w -X boxherd/internal/core.Version=$(VERSION)
BUILD   := CGO_ENABLED=0 go build -trimpath -ldflags '$(LDFLAGS)'
TARGETS := darwin/arm64 darwin/amd64 linux/arm64 linux/amd64
GO_IMAGE   ?= golang:1.27
LINT_IMAGE ?= golangci/golangci-lint:v2.16.0
# Mount the sources read-only: containers must not write to the working tree.
IN_DOCKER := docker run --rm -v '$(CURDIR)':/src:ro -w /src \
	-v boxherd-gomod:/go/pkg/mod -v boxherd-gocache:/root/.cache

.PHONY: all fmt fmt-check lint test ui ui-check build dist check e2e test-docker lint-docker install clean

all: build

fmt:
	golangci-lint fmt ./...
	cd ui && pnpm run format

fmt-check:
	golangci-lint fmt --diff ./...

lint:
	go vet ./...
	golangci-lint run ./...

test:
	go test -race ./...

ui:
	cd ui && pnpm install --frozen-lockfile && pnpm run build
	touch internal/web/static/.keep

ui-check:
	cd ui && pnpm install --frozen-lockfile && pnpm run lint && pnpm run check && pnpm run test

build: ui
	$(BUILD) -o bin/boxherd ./cmd/boxherd

dist: ui
	@rm -rf dist && mkdir -p dist
	@for t in $(TARGETS); do \
		echo "building $$t"; \
		GOOS=$${t%/*} GOARCH=$${t#*/} $(BUILD) -o dist/boxherd-$${t%/*}-$${t#*/} ./cmd/boxherd || exit 1; \
	done
	cd dist && shasum -a 256 boxherd-* > SHA256SUMS

check: fmt-check lint test ui-check build

# Real connections between two containers: pairing, SSH and jobs end to end.
e2e: ui
	test/e2e/run.sh

test-docker:
	$(IN_DOCKER) $(GO_IMAGE) go test -race ./...

lint-docker:
	$(IN_DOCKER) $(LINT_IMAGE) golangci-lint run ./...

install: build
	scripts/install.sh bin/boxherd

clean:
	rm -rf bin dist
