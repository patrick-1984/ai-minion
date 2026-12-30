# Minion build, test and release helpers (AD-24, AD-25). See CONTRIBUTING.md.
#
# Tool versions are pinned to the architecture spine (Stack table).

MODULE        := github.com/patrick-1984/ai-minion
GOLANGCI_LINT ?= golangci-lint
GOVULNCHECK   ?= go run golang.org/x/vuln/cmd/govulncheck@v1.9.0

VERSION ?= dev
COMMIT  ?= $(shell git rev-parse --short=12 HEAD 2>/dev/null || echo dev)
DATE    ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)

LDFLAGS := -s -w \
	-X $(MODULE)/internal/version.Version=$(VERSION) \
	-X $(MODULE)/internal/version.Commit=$(COMMIT) \
	-X $(MODULE)/internal/version.Date=$(DATE)

# GOOS/GOARCH[/GOARM] triples built by "make cross" (AD-24 targets).
CROSS_TARGETS := linux/amd64 linux/arm64 linux/arm/7 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64
CROSS_JOBS ?= 2

.DEFAULT_GOAL := build
# Extra build tags for the tests, for example TAGS=tmux to include the
# tmux-tagged tests (CI always does).
TAGS ?=
TESTTAGS := $(if $(TAGS),-tags $(TAGS))

# Build contexts (GOOS/GOARCH) linted in addition to the host: files with a GOOS
# or GOARCH suffix or build constraint are invisible to the other contexts.
# The list is the release matrix (CROSS_TARGETS without GOARM). The tmux and e2e
# tagged files are linted in every context (LINT_TAGS).
LINT_TARGETS := linux/amd64 linux/arm64 linux/arm windows/amd64 windows/arm64 darwin/amd64 darwin/arm64
LINT_TAGS    := tmux,e2e

.PHONY: tray check-headless build cross test test-race lint lint-checks lint-contexts lint-negative check-english check-private-names check-tmux check-docs check-spec check-compose check-skeleton vuln e2e snapshot clean help

help: ## List the targets
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | sed -E 's/:.*## /\t/'

build: ## Build bin/minion (CGO_ENABLED=0, version injected through -ldflags)
	CGO_ENABLED=0 go build -trimpath -ldflags '$(LDFLAGS)' -o bin/minion ./cmd/minion

cross: ## Build every release target in parallel into bin/cross/ (CGO_ENABLED=0)
	+$(MAKE) --no-print-directory -j$(CROSS_JOBS) $(addprefix cross-,$(CROSS_TARGETS))

.PHONY: $(addprefix cross-,$(CROSS_TARGETS))
$(addprefix cross-,$(CROSS_TARGETS)): cross-%:
	@set -e; t='$*'; \
		os=$${t%%/*}; rest=$${t#*/}; arch=$${rest%%/*}; arm=; name=$$os-$$arch; \
		if [ "$$rest" != "$$arch" ]; then arm=$${rest#*/}; name=$$os-armv$$arm; fi; \
		ext=; [ "$$os" = windows ] && ext=.exe; \
		echo "build $$name"; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch GOARM=$$arm \
			go build -trimpath -ldflags '$(LDFLAGS)' -o bin/cross/minion-$$name$$ext ./cmd/minion

tray: ## Build bin/minion-tray (the opt-in desktop tray; macOS needs CGO_ENABLED=1)
	go build -trimpath -ldflags '$(LDFLAGS)' -o bin/minion-tray ./cmd/minion-tray

check-headless: ## Fail if a headless package imports a GUI library, or the tray builds for armv7
	scripts/check-headless.sh

test: ## Run all tests (TAGS=tmux adds the tmux-tagged tests)
	go test -timeout 20m $(TESTTAGS) ./...

test-race: ## Run all tests with the race detector, needs CGO (TAGS=tmux adds the tmux-tagged tests)
	CGO_ENABLED=1 go test -race -timeout 20m $(TESTTAGS) ./...

lint: lint-checks lint-contexts ## Run go vet, release-context golangci-lint, tmux, English, private-name, documentation-link, skeleton and headless checks

lint-checks: check-spec check-tmux check-english check-private-names check-docs check-skeleton check-headless
	go vet -tags $(LINT_TAGS) ./...

lint-contexts:
	@set -e; for t in $(LINT_TARGETS); do \
		echo "golangci-lint GOOS=$${t%/*} GOARCH=$${t#*/} tags=$(LINT_TAGS)"; \
		GOOS=$${t%/*} GOARCH=$${t#*/} $(GOLANGCI_LINT) run --build-tags $(LINT_TAGS) ./...; \
	done

lint-negative: ## Check forbidden and allowed import fixtures in batches (scratch copy)
	GOLANGCI_LINT='$(GOLANGCI_LINT)' scripts/lint-negative.sh

check-spec: ## Check OpenSpec, transitions, evidence selectors and source registration coverage
	python3 -B -m unittest discover -s scripts/specmap
	node --check scripts/specmap/map.js
	python3 -B scripts/specmap/check.py --strict $(if $(filter Linux,$(shell uname -s)),--live)

check-private-names: ## Fail if an owner-internal name (private domain or Hub host name, internal address, device or Wi-Fi name; the app ID is allowed) is in the tree
	scripts/check-private-names.sh

check-english: ## Fail on non-English letters in internal/ Go files (every line) and docs/
	scripts/check-english.sh
	scripts/selftest-english.sh

# Tests may use tmux only through internal/testutil/tmuxtest on a private
# socket (AD-25). scripts/checktmux parses the test files (nested and
# multi-line calls included) and fails on kill-server or a direct tmux exec.
check-tmux: ## Fail if a test runs tmux directly or uses kill-server (AD-25)
	go run ./scripts/checktmux internal test cmd

check-docs: ## Fail on a broken relative link, anchor or missing README backlink in the user documentation (no network)
	go run ./scripts/checkdocs .

check-compose: ## Validate deploy/compose/*.yaml with docker compose config (dummy environment; needs the docker CLI with the compose plugin, not a daemon)
	scripts/selftest-compose.sh
	scripts/check-compose.sh

check-skeleton: ## Fail if a package lacks doc.go with purpose and owner story, or if CONTRIBUTING.md and the Makefile or CI disagree
	scripts/check-skeleton.sh

vuln: ## Run govulncheck (golang.org/x/vuln v1.9.0)
	$(GOVULNCHECK) ./...

e2e: ## Run the end-to-end tests (build tag e2e)
	go test -race -tags e2e -timeout 18m -count=1 ./test/e2e/...

snapshot: ## Build the native Worker snapshot archives, SBOMs and packages
	@set -e; for artifact in worker-linux worker-macos worker-windows worker-packages; do \
		scripts/release/build-$$artifact.sh v0.0.0-rc.1 dist; \
	done

clean: ## Remove build output
	rm -rf bin dist

openapi: ## Write docs/api/openapi.json, the API description generated from the operation catalog (ops.OpenAPI)
	go run ./scripts/openapi docs/api/openapi.json

.PHONY: openapi
