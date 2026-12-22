BINARY ?= pvmt
PREFIX ?= $(HOME)/.local
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo "dev")
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo "none")
DATE    ?= $(shell date -u +"%Y-%m-%dT%H:%M:%SZ")

LDFLAGS := -X github.com/jcrussell/solvent-streets/internal/build.Version=$(VERSION) \
	-X github.com/jcrussell/solvent-streets/internal/build.Commit=$(COMMIT) \
	-X github.com/jcrussell/solvent-streets/internal/build.Date=$(DATE)

.PHONY: build test test-js e2e clean wasm lint lint-js gendocs release-dry-run release-check site site-unchecked site-clean site-report deploy \
	fmt vet tidy cover install pre-commit vuln test-hooks

# wasm_exec.js is copied with install -m, not cp: a module-cache toolchain's
# GOROOT is read-only (0444), and cp would carry that mode over and fail the
# next build's copy.
wasm:
	@mkdir -p internal/export/wasm
	GOOS=js GOARCH=wasm go build -o internal/export/wasm/pvmt.wasm ./cmd/wasm/pvmt
	install -m 0644 "$$(go env GOROOT)/lib/wasm/wasm_exec.js" internal/export/wasm/wasm_exec.js

# go generate vendors the pages' map and chart libraries from node_modules
# (internal/export/internal/libsgen); without node_modules the site loads
# them from their CDN.
build: wasm
	go generate ./internal/export
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o $(BINARY) ./cmd/pvmt

install: build
	@mkdir -p $(PREFIX)/bin
	install -m 0755 $(BINARY) $(PREFIX)/bin/$(BINARY)
	@echo "installed $(BINARY) to $(PREFIX)/bin/$(BINARY)"

# wasm: integration/ checks the real embedded forecast WASM; unit tests run on
# fakes and pass without it.
test: wasm
	go test -race ./...

# Table test for the commit-msg hook's conventional-commit check.
test-hooks:
	sh scripts/check-commit-msg_test.sh

# Dev tools are pinned as go tool lines in tools/go.mod, kept apart from
# the app's go.mod so their dependencies never reach it.
TOOL := go tool -modfile=tools/go.mod

# CI runs this same target. Scans the stdlib of the toolchain go.mod's
# `go` line selects.
vuln:
	$(TOOL) govulncheck ./...

# Real-network e2e, built only with the e2e tag so `make test` stays
# hermetic. Hits Overpass and friends; 429/504 from upstream is flakiness,
# not a code bug. -timeout sits above the test's own 20-minute budget so a
# slow upstream fails with the stage it ran out in.
e2e:
	go test -tags e2e -race -timeout=25m -run TestE2ENetwork ./integration/...

lint:
	$(TOOL) golangci-lint config verify
	$(TOOL) golangci-lint run

# npm ci when node_modules is missing or older than the lockfile. npm writes
# node_modules/.package-lock.json on every install, so a lockfile pulled in
# after the last install (a Dependabot bump) is newer than it and reinstalls;
# testing against a stale node_modules can pass or fail differently from CI.
NPM_CI = @if [ ! -e node_modules/.package-lock.json ] || [ package-lock.json -nt node_modules/.package-lock.json ]; then npm ci; fi

# Lint + type-check the browser JS extracted from the export templates
# (internal/export/templates/*.js). Installs the pinned devDeps with $(NPM_CI).
# typecheck is `tsc --checkJs` over the JSDoc-annotated sources
# (see tsconfig.json); both are hard gates.
lint-js:
	$(NPM_CI)
	npm run lint
	npm run typecheck

# Executing JS tests for the export templates' scripts.
# Driven from the Go side (internal/export TestJS) because the DOM the specs run
# against is rendered from index.html.tmpl — a Go template — so a hand-written
# HTML fixture would drift from it silently. `go test ./...` SKIPS these when
# node or node_modules are absent, which is why this is a separate target and a
# separate CI job rather than part of `make test`.
test-js:
	$(NPM_CI)
	go test -count=1 -run 'TestJS|TestLibs' ./internal/export/

fmt:
	gofmt -w ./cmd ./internal ./pkg

vet:
	go vet ./...

tidy:
	go mod tidy

cover: wasm
	go test -race -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out

pre-commit: fmt vet lint lint-js

gendocs:
	go run ./cmd/gendocs

release-dry-run:
	goreleaser release --snapshot --clean --skip=publish

# Checks a release needs and CI does not run: every migration the release
# ships is pinned in releasedMigrations (internal/db/migrations_test.go). The
# release workflow runs this before publishing.
release-check:
	go test -tags release -count=1 -run '^TestReleasedMigrations_' ./internal/db

clean:
	rm -f $(BINARY) coverage.out
	rm -rf dist/ bin/

# The site is always ./site: deploy runs git inside it. override keeps a
# command-line SITE_DIR from pointing that at the repository itself.
override SITE_DIR := site
# The combined [[include]] config that unions every example into one tagged
# site (examples/all/pvmt.toml). pvmt resolves its config from the working
# directory, so the site's pvmt commands run from there.
SITE_PVMT := cd examples/all && go run -ldflags "$(LDFLAGS)" $(CURDIR)/cmd/pvmt

# Refuses incomplete data first: status exits 1 listing each layer never
# ingested, or whose newest attempt failed, with the command that retries it.
# To publish anyway, run `make site-unchecked`. The check leaves out --stale on
# purpose: the site exports the newest snapshot, which `snapshots create`
# accepted as coherent, and every row --stale adds is about a later compute
# the site does not read.
site: wasm
	$(SITE_PVMT) status --all --incomplete --exit-status
	$(SITE_PVMT) export -o "$(CURDIR)/$(SITE_DIR)" --clean

# make site without the data-completeness check.
site-unchecked: wasm
	$(SITE_PVMT) export -o "$(CURDIR)/$(SITE_DIR)" --clean

site-clean:
	rm -rf $(SITE_DIR)

# The pre-publish audit of the exported site, including each city's file
# sizes against their budgets.
site-report:
	go run ./cmd/pvmt check-site $(SITE_DIR)

# Publishes only a site built from committed code (make site stamps git
# describe --dirty into the page) that passes the check-site audit.
deploy: site-report
	@st=$$(git status --porcelain) || exit 1; \
		test -z "$$st" || { git status --short; echo "commit, then rebuild with 'make site' before deploying"; exit 1; }
	@cd $(SITE_DIR) && \
		git init -q && \
		git remote add origin "$$(git -C .. remote get-url origin)" && \
		git add . && \
		git commit -q -m "Deploy site" && \
		git push -f origin HEAD:gh-pages && \
		rm -rf .git
	@echo "Deployed to gh-pages branch"
