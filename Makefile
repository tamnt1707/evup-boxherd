VERSION ?= 0.1.0
LDFLAGS := -s -w -X boxherd/internal/core.Version=$(VERSION)
BUILD   := CGO_ENABLED=0 go build -trimpath -ldflags '$(LDFLAGS)'
APP        := bin/Boxherd.app
# The oldest macOS the app runs on; Info.plist says the same.
MACOS_MIN  := 13.0
APP_ENV    := CGO_ENABLED=1 MACOSX_DEPLOYMENT_TARGET=$(MACOS_MIN) \
	CGO_CFLAGS=-mmacosx-version-min=$(MACOS_MIN) CGO_LDFLAGS=-mmacosx-version-min=$(MACOS_MIN)
# The translucent sidebar needs one private call, to stop the webview painting a
# background. Without this tag Wails leaves it opaque.
APP_TAGS   := private_mac_apis
TARGETS := darwin/arm64 darwin/amd64 linux/arm64 linux/amd64
GO_IMAGE   ?= golang:1.27
LINT_IMAGE ?= golangci/golangci-lint:v2.16.0
# Mount the sources read-only: containers must not write to the working tree.
IN_DOCKER := docker run --rm -v '$(CURDIR)':/src:ro -w /src \
	-v boxherd-gomod:/go/pkg/mod -v boxherd-gocache:/root/.cache

.PHONY: all fmt fmt-check lint test ui ui-check build dist check e2e test-docker lint-docker install app app-install app-check dmg clean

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

# The Mac app is a module of its own (app/), so none of the targets above
# needs Wails or cgo.
app: ui
	rm -rf $(APP)
	mkdir -p $(APP)/Contents/MacOS $(APP)/Contents/Resources
	cd app && $(APP_ENV) go build -trimpath -tags production,$(APP_TAGS) -ldflags '$(LDFLAGS)' \
		-o ../$(APP)/Contents/MacOS/Boxherd .
	sed 's/__VERSION__/$(VERSION)/g' app/Info.plist > $(APP)/Contents/Info.plist
	cp app/icon.icns $(APP)/Contents/Resources/icon.icns
	codesign --sign - --force $(APP)

app-install: app
	mkdir -p "$(HOME)/Applications"
	rm -rf "$(HOME)/Applications/Boxherd.app"
	ditto $(APP) "$(HOME)/Applications/Boxherd.app"

# The drag-and-drop installer, for the architecture of this Mac. ditto and ln
# overwrite what an earlier run staged; make clean removes it.
DMG_STAGE := bin/dmg

dmg: app
	mkdir -p $(DMG_STAGE) dist
	ditto $(APP) $(DMG_STAGE)/Boxherd.app
	ln -sfn /Applications $(DMG_STAGE)/Applications
	hdiutil create -volname Boxherd -srcfolder $(DMG_STAGE) -format UDZO -ov \
		"dist/Boxherd-$(VERSION)-$$(cd app && go env GOARCH).dmg"

app-check:
	cd app && $(APP_ENV) go test -tags $(APP_TAGS) ./... && $(APP_ENV) go vet -tags $(APP_TAGS) ./...

clean:
	rm -rf bin dist
