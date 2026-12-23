# A release passes its tag. Anything else is a development build, which is never
# offered an update.
VERSION ?= 0.0.0-dev
# macOS takes numbers only in Info.plist.
PLIST_VERSION = $(firstword $(subst -, ,$(VERSION)))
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
# The architecture the app and its disk image are built for: arm64 or amd64.
APP_ARCH ?= $(shell go env GOARCH)
# Every file of a release, apart from SHA256SUMS itself.
RELEASE_ASSETS = $(subst /,-,$(TARGETS:%=boxherd-%)) \
	Boxherd-$(VERSION)-arm64.dmg Boxherd-$(VERSION)-amd64.dmg
GO_IMAGE   ?= golang:1.27
LINT_IMAGE ?= golangci/golangci-lint:v2.16.0
# Mount the sources read-only: containers must not write to the working tree.
IN_DOCKER := docker run --rm -v '$(CURDIR)':/src:ro -w /src \
	-v boxherd-gomod:/go/pkg/mod -v boxherd-gocache:/root/.cache

.PHONY: all fmt fmt-check lint test ui ui-check build dist check e2e test-docker lint-docker install app app-install app-check dmg checksums release clean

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
	cd app && $(APP_ENV) GOARCH=$(APP_ARCH) go build -trimpath -tags production,$(APP_TAGS) -ldflags '$(LDFLAGS)' \
		-o ../$(APP)/Contents/MacOS/Boxherd .
	sed 's/__VERSION__/$(PLIST_VERSION)/g' app/Info.plist > $(APP)/Contents/Info.plist
	cp app/icon.icns $(APP)/Contents/Resources/icon.icns
	codesign --sign - --force $(APP)

app-install: app
	mkdir -p "$(HOME)/Applications"
	rm -rf "$(HOME)/Applications/Boxherd.app"
	ditto $(APP) "$(HOME)/Applications/Boxherd.app"

# The drag-and-drop installer, for APP_ARCH. The app is built where it is staged,
# so bin/Boxherd.app is not touched. ln overwrites what an earlier run left.
DMG_STAGE = bin/dmg-$(APP_ARCH)

dmg:
	$(MAKE) app APP=$(DMG_STAGE)/Boxherd.app
	mkdir -p dist
	ln -sfn /Applications $(DMG_STAGE)/Applications
	hdiutil create -volname Boxherd -srcfolder $(DMG_STAGE) -format UDZO -ov \
		"dist/Boxherd-$(VERSION)-$(APP_ARCH).dmg"

# The checksums of a release, over `make dist` and both disk images. It fails
# when one of them is missing.
# Build and publish a release from this Mac; see scripts/release.sh.
release:
	scripts/release.sh "$(VERSION)"

checksums:
	cd dist && shasum -a 256 $(RELEASE_ASSETS) > SHA256SUMS

app-check:
	cd app && $(APP_ENV) go test -tags $(APP_TAGS) ./... && $(APP_ENV) go vet -tags $(APP_TAGS) ./...

clean:
	rm -rf bin dist
