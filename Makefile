BINARY ?= pvmt
PREFIX ?= $(HOME)/.local
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo "dev")
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo "none")
DATE    ?= $(shell date -u +"%Y-%m-%dT%H:%M:%SZ")

# go.mod declares the floor Go version. WASM builds embedded into the
# main binary via go:embed must use a matching toolchain or runtime
# semantics may drift between cmd/wasm/pvmt and cmd/pvmt.
GO_MOD_VERSION := $(shell awk '/^go /{print $$2; exit}' go.mod)

LDFLAGS := -X github.com/jcrussell/solvent-streets/internal/build.Version=$(VERSION) \
	-X github.com/jcrussell/solvent-streets/internal/build.Commit=$(COMMIT) \
	-X github.com/jcrussell/solvent-streets/internal/build.Date=$(DATE)

.PHONY: build test test-js e2e clean wasm vendor lint lint-js gendocs release-dry-run release-check site site-clean site-report deploy \
	fmt vet tidy cover help install pre-commit vuln test-hooks

# wasm_exec.js is copied with install -m, not cp: a module-cache toolchain's
# GOROOT is read-only (0444), and cp would carry that mode over and fail the
# next build's copy.
wasm:
	@want="$(GO_MOD_VERSION)"; \
	  host=$$(go env GOVERSION | sed 's/^go//'); \
	  if [ "$${host%.*}" != "$${want%.*}" ]; then \
	    echo "warning: go.mod declares go $$want; host has go $$host — WASM may drift from main build"; \
	  fi
	@mkdir -p internal/export/wasm
	GOOS=js GOARCH=wasm go build -o internal/export/wasm/pvmt.wasm ./cmd/wasm/pvmt
	install -m 0644 "$$(go env GOROOT)/lib/wasm/wasm_exec.js" internal/export/wasm/wasm_exec.js

# The pages' third-party libraries (internal/export/libs.go), copied from
# node_modules so the binary serves them and a site loads without a CDN.
# Without node_modules this warns and the binary falls back to the CDN copies.
# Their license texts go with them in one file (export.LibLicensesFile), which
# the site and the release archives carry: a section per package, headed by
# its name. A file missing from an installed package fails the build: a
# partial set would build a binary whose export refuses to run.
VENDOR_FILES := maplibre-gl/dist/maplibre-gl.js maplibre-gl/dist/maplibre-gl.css chart.js/dist/chart.umd.js
VENDOR_LICENSES := maplibre-gl/LICENSE.txt chart.js/LICENSE.md
VENDOR_LICENSES_OUT := internal/export/vendor/THIRD-PARTY-LICENSES.txt
vendor:
	@if [ -d node_modules/maplibre-gl ] && [ -d node_modules/chart.js ]; then \
	  for f in $(VENDOR_FILES); do \
	    install -m 0644 node_modules/$$f internal/export/vendor/ || { echo "ERROR: node_modules/$$f is missing; fix VENDOR_FILES or the package version"; exit 1; }; \
	  done; \
	  { echo "Licenses of the third-party libraries this site and pvmt carry."; \
	    for f in $(VENDOR_LICENSES); do \
	      printf '\n========================================\n%s\n========================================\n\n' "$${f%%/*}"; \
	      cat node_modules/$$f || { echo "ERROR: node_modules/$$f is missing; fix VENDOR_LICENSES or the package version" >&2; exit 1; }; \
	    done; } > $(VENDOR_LICENSES_OUT) || exit 1; \
	else \
	  echo "warning: node_modules missing (run 'npm ci'); the site will load its libraries from their CDN"; \
	fi

build: wasm vendor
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

# Pinned, not @latest; CI runs this same target. Scans the
# stdlib of the toolchain go.mod's `go` line selects.
GOVULNCHECK_VERSION := v1.9.0
vuln:
	go run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) ./...

# Real-network e2e. Gated by PVMT_E2E_NETWORK=1 so `make test` stays
# hermetic. Hits Overpass and friends; 429/504 from upstream is flakiness,
# not a code bug. -timeout sits above the test's own 20-minute budget so a
# slow upstream fails with the stage it ran out in.
e2e:
	PVMT_E2E_NETWORK=1 go test -race -timeout=25m -run TestE2ENetwork ./integration/...

# Pinned floor lives in .golangci-version; CI pins the action to that same
# version. Local installs that drift warn but do not fail (CI is the gate).
lint:
	@floor=$$(cat .golangci-version); installed=$$(golangci-lint --version 2>/dev/null | awk '{print $$4}'); \
		if [ -n "$$installed" ] && [ "v$$installed" != "$$floor" ]; then \
			echo "warning: golangci-lint v$$installed installed, floor is $$floor (.golangci-version)"; \
		fi
	golangci-lint config verify
	golangci-lint run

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

# The validation figures that come from a computed database: the paved areas
# of pkg/cmd/validate/reference.json, the cohorts of the budgeted backtest
# fixture and the generated tables of docs/validation.md (cmd/genvalidation).
# Reads the database read-only, from the newest snapshot; review the diff.
# GENVALIDATION_FLAGS passes flags through, e.g. --snapshot NAME, --latest or
# --check (write nothing, exit 1 if a file would change).
.PHONY: validation-figures
validation-figures:
	go run ./cmd/genvalidation $(GENVALIDATION_FLAGS)

release-dry-run:
	goreleaser release --snapshot --clean --skip=publish

# Checks a release needs and CI does not run: every migration the release
# ships is pinned in releasedMigrations (internal/db/migrations_test.go). The
# release workflow runs this before publishing.
release-check:
	PVMT_RELEASE_CHECK=1 go test -count=1 -run '^TestReleasedMigrations_' ./internal/db

clean:
	rm -f $(BINARY) coverage.out
	rm -rf dist/ bin/

help:
	@echo "Targets:"
	@echo "  build         build WASM + binary (default for releases)"
	@echo "  install       build and install to \$$PREFIX/bin (default: ~/.local/bin)"
	@echo "  test          go test -race ./..."
	@echo "  test-hooks    table test for scripts/check-commit-msg.sh (the commit-msg hook)"
	@echo "  vuln          govulncheck (pinned) over ./... with the go.mod toolchain"
	@echo "  lint          golangci-lint run (pinned in .golangci-version)"
	@echo "  lint-js       eslint + tsc --checkJs the export template JS (app.js/game.js)"
	@echo "  test-js       executing jsdom tests for app.js (needs node + npm ci)"
	@echo "  fmt           gofmt -w on cmd/internal/pkg"
	@echo "  vet           go vet ./..."
	@echo "  tidy          go mod tidy"
	@echo "  cover         coverage report (writes coverage.out)"
	@echo "  pre-commit    fmt + vet + lint + lint-js (run by hand; not a git hook)"
	@echo "  wasm          rebuild forecast WASM (embedded into binary)"
	@echo "  e2e           live-network tests in integration/ (slow; needs the upstreams)"
	@echo "  gendocs       regenerate docs/reference/, manpages/ and completions/ from cobra"
	@echo "  release-dry-run  goreleaser snapshot build into dist/, nothing published"
	@echo "  release-check    checks a release needs that CI skips (every migration hash pinned)"
	@echo "  site          render the combined tagged static site to \$$SITE_DIR (refuses incomplete data; SITE_ALLOW_INCOMPLETE=1 overrides)"
	@echo "                from each city's newest snapshot; never creates one (needs each included"
	@echo "                example ingested, computed and snapshotted: pvmt snapshots create <name>)"
	@echo "  site-clean    remove \$$SITE_DIR"
	@echo "  site-report   per-file size totals and per-city budgets over \$$SITE_DIR"
	@echo "  deploy        push existing \$$SITE_DIR to gh-pages (run 'make site' first; refuses a"
	@echo "                dirty tree or a site that fails site-report)"
	@echo "  clean         remove build outputs"

SITE_DIR := site
# Directory holding the combined [[include]] config that unions every example
# into one tagged site (see examples/all/pvmt.toml). `pvmt` resolves its config
# from the working directory, so `make site` runs the exporter from there.
SITE_CONFIG_DIR := examples/all

# The site refuses to build while a city's data is incomplete: a layer never
# ingested, or one whose newest attempt failed (`pvmt status --all
# --incomplete`, which prints each such layer with the command that retries
# it). SITE_ALLOW_INCOMPLETE=1 builds it anyway.
#
# The gate leaves out --stale on purpose. --stale compares each city's latest
# compute with its inputs, but the site exports the newest snapshot, which
# `snapshots create` accepted as coherent when it froze it. Every row --stale
# adds is about a later compute the site does not read: an ingest since the
# snapshot, a hashed setting or ComputeEpoch change (old snapshots still
# export, with a warning),
# or an optional part (service coverage, census) the snapshot was allowed to
# go without. Refusing those would block republishing a good snapshot.
site: wasm
	@if [ "$(SITE_ALLOW_INCOMPLETE)" = 1 ]; then \
		echo "SITE_ALLOW_INCOMPLETE=1: building the site without the data-completeness check"; \
	else \
		out=$$(cd $(SITE_CONFIG_DIR) && go run -ldflags "$(LDFLAGS)" $(CURDIR)/cmd/pvmt status --all --incomplete --exit-status 2>&1); rc=$$?; \
		printf '%s\n' "$$out"; \
		if [ $$rc -eq 1 ] && printf '%s\n' "$$out" | grep -qE '^[1-9][0-9]* of [0-9]+ cities incomplete$$'; then \
			echo "ERROR: the layers above are incomplete. Run their retry commands, or build anyway with SITE_ALLOW_INCOMPLETE=1 make site"; \
			exit 1; \
		elif [ $$rc -ne 0 ]; then \
			echo "ERROR: the data-completeness check itself failed (pvmt status exited $$rc); fix that before building the site"; \
			exit $$rc; \
		fi; \
	fi
	cd $(SITE_CONFIG_DIR) && go run -ldflags "$(LDFLAGS)" $(CURDIR)/cmd/pvmt export -o "$(CURDIR)/$(SITE_DIR)" --clean

site-clean:
	rm -rf $(SITE_DIR)

# Where the site's bytes live: the SIZES check of `pvmt check-site`, which
# reports a per-city figure for each data file against its budget and a total
# for the shared assets. The rest of the audit runs too (it is read-only and
# cheap), so this target exits with check-site's own status — a tree that FAILs
# the audit must not report success just because the size lines printed. The
# full output is dumped whenever the run failed or the size report is missing.
site-report:
	@if [ ! -d "$(SITE_DIR)" ]; then \
		echo "ERROR: $(SITE_DIR)/ does not exist — run 'make site' first"; exit 1; \
	fi
	@out=$$(go run ./cmd/pvmt check-site "$(SITE_DIR)" 2>&1); rc=$$?; \
		if printf '%s\n' "$$out" | grep 'sizes:'; then \
			[ $$rc -eq 0 ] || printf '%s\n' "$$out"; \
		else \
			printf '%s\n' "$$out"; [ $$rc -ne 0 ] || rc=1; \
		fi; \
		exit $$rc

# Publishes only a site built from committed code that passes the site gate:
# it refuses a working tree with uncommitted changes (make site stamps git
# describe --dirty into the page), then runs site-report, whose check-site
# audit must pass.
deploy:
	@if [ "$(SITE_DIR)" = "." ] || [ "$(SITE_DIR)" = ".." ] || [ "$(SITE_DIR)" = "/" ]; then \
		echo "ERROR: SITE_DIR must not be '.', '..', or '/'"; exit 1; \
	fi
	@if [ ! -d "$(SITE_DIR)" ]; then \
		echo "ERROR: $(SITE_DIR)/ does not exist — run 'make site' first"; exit 1; \
	fi
	@st=$$(git status --porcelain) || exit 1; \
		if [ -n "$$st" ]; then \
			printf '%s\n' "$$st"; \
			echo "ERROR: the working tree has uncommitted changes; commit them, then rebuild with 'make site' before deploying"; \
			exit 1; \
		fi
	@$(MAKE) --no-print-directory site-report
	@cd $(SITE_DIR) && \
		git init -q && \
		git remote add origin "$$(git -C .. remote get-url origin)" && \
		git add . && \
		git commit -q -m "Deploy site" && \
		git push -f origin HEAD:gh-pages && \
		rm -rf .git
	@echo "Deployed to gh-pages branch"
