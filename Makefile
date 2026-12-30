# Built binaries will be placed here
DIST_PATH  	  ?= dist

# Default flags used by the test, testci, testcover targets
COVERAGE_PATH ?= coverage.txt
COVERAGE_ARGS ?= -covermode=atomic -coverprofile=$(COVERAGE_PATH)
TEST_ARGS     ?= -race

# 3rd party tools
GOFUMPT     := go run mvdan.cc/gofumpt@v0.9.2
# keep goreleaser version in sync with .github/workflows/release.yaml
GORELEASER  := go run github.com/goreleaser/goreleaser/v2@v2.20.7
PINACT      := go run github.com/suzuki-shunsuke/pinact/v4/cmd/pinact@v4.1.0
REFLEX      := go run github.com/cespare/reflex@v0.3.2
REVIVE      := go run github.com/mgechev/revive@v1.15.0
STATICCHECK := go run honnef.co/go/tools/cmd/staticcheck@2026.1

# Host and port to use when running locally via `make run` or `make watch`
HOST ?= 127.0.0.1
PORT ?= 8080

# Tag and architecture to use when building docker images via `make image`
IMAGE_VERSION ?= $(shell git rev-parse --short HEAD)
IMAGE_TAG     ?= mccutchen/go-httpbin:$(IMAGE_VERSION)
IMAGE_ARCH    ?= $(shell go env GOARCH)

# Docker build context, populated with prebuilt binaries as expected by the
# Dockerfile
IMAGE_CONTEXT = $(DIST_PATH)/image


# =============================================================================
# build
# =============================================================================
build:
	mkdir -p $(DIST_PATH)
	GIT_COMMIT=$$(git describe --always --dirty 2>/dev/null || echo "unknown"); \
	BUILD_DATE=$$(date -u +%Y-%m-%dT%H:%M:%SZ); \
	CGO_ENABLED=0 \
	go build -ldflags="-s -w -X main.commit=$$GIT_COMMIT -X main.buildDate=$$BUILD_DATE" -o $(DIST_PATH)/go-httpbin ./cmd/go-httpbin
.PHONY: build

buildexamples: build
	./examples/build-all
.PHONY: buildexamples

buildtests:
	CGO_ENABLED=0 go test -ldflags="-s -w" -v -c -o $(DIST_PATH)/go-httpbin.test ./httpbin
.PHONY: buildtests

clean:
	rm -rf $(DIST_PATH) $(COVERAGE_PATH) .integrationtests
.PHONY: clean


# =============================================================================
# test
# =============================================================================
test:
	go test $(TEST_ARGS) ./...
.PHONY: test

# Test command to run for continuous integration, which includes code coverage
# based on codecov.io's documentation:
# https://github.com/codecov/example-go/blob/b85638743b972bd0bd2af63421fe513c6f968930/README.md
testci: build buildexamples
	AUTOBAHN_TESTS=1 go test $(TEST_ARGS) $(COVERAGE_ARGS) ./...
.PHONY: testci

testcover: testci
	go tool cover -html=$(COVERAGE_PATH)
.PHONY: testcover

# Run the autobahn fuzzingclient test suite
testautobahn:
	AUTOBAHN_TESTS=1 AUTOBAHN_OPEN_REPORT=1 go test -v -run ^TestWebSocketServer$$ $(TEST_ARGS) ./...
.PHONY: autobahntests


# ===========================================================================
# linting/formatting
# ===========================================================================
lint:
	$(GOFUMPT) -d .
	go vet ./...
	$(REVIVE) -set_exit_status ./...
	$(STATICCHECK) ./...
.PHONY: lint

fmt:
	$(GOFUMPT) -w .
.PHONY: fmt

update-actions:
	GITHUB_TOKEN=$(shell gh auth token) $(PINACT) run --update
.PHONY: update-actions

# =============================================================================
# run locally
# =============================================================================
run: build
	HOST=$(HOST) PORT=$(PORT) $(DIST_PATH)/go-httpbin
.PHONY: run

watch:
	$(REFLEX) -s -r '\.(go|html|tmpl)$$' make run
.PHONY: watch


# =============================================================================
# docker images
#
# Note: official release images are built by goreleaser, see below.
# =============================================================================
image:
	GOOS=linux GOARCH=$(IMAGE_ARCH) $(MAKE) build DIST_PATH=$(IMAGE_CONTEXT)/linux/$(IMAGE_ARCH)
	DOCKER_BUILDKIT=1 docker build --platform linux/$(IMAGE_ARCH) -t $(IMAGE_TAG) -f Dockerfile $(IMAGE_CONTEXT)
.PHONY: image


# ===========================================================================
# Release
# ===========================================================================
#
# Note: Releases are built automatically via the release.yaml GitHub Actions
# workflow when a new version tag is pushed. See RELEASING.md for details.
#
# The release target creates a draft GitHub release, which must then be published
# manually.
#
# The release target requires valid values for these env vars:
#
#   QUILL_SIGN_P12
#   QUILL_SIGN_PASSWORD
#   QUILL_NOTARY_ISSUER
#   QUILL_NOTARY_KEY_ID
#   QUILL_NOTARY_KEY
#
# See quill's usage docs[1] and goreleaser's macOS notarization docs[2] for
# more info about these values and how to generate them.
#
# [1]: https://github.com/anchore/quill/blob/main/README.md#usage
# [2]: https://goreleaser.com/customization/notarize/
# ===========================================================================
release: clean
	$(GORELEASER) release --clean --verbose
.PHONY: release

release-dry-run: clean
	# --snapshot does not imply --skip=sign, and signing would publish a record to
	# a public transparency log
	$(GORELEASER) release --clean --verbose --snapshot --skip=sign
.PHONY: release-dry-run
