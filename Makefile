BINARY ?= pvmt
PREFIX ?= $(HOME)/.local
# -dirty for an untracked file too, which git describe --dirty leaves out: go
# build compiles it all the same.
VERSION ?= $(shell v=$$(git describe --tags --always 2>/dev/null) || { echo dev; exit; }; \
	test -z "$$(git status --porcelain)" || v=$$v-dirty; echo $$v)
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo "none")
DATE    ?= $(shell date -u +"%Y-%m-%dT%H:%M:%SZ")

LDFLAGS := -X github.com/jcrussell/solvent-streets/internal/build.Version=$(VERSION) \
	-X github.com/jcrussell/solvent-streets/internal/build.Commit=$(COMMIT) \
	-X github.com/jcrussell/solvent-streets/internal/build.Date=$(DATE)

# Dev tools are pinned as go tool lines in tools/go.mod, kept apart from
# the app's go.mod so their dependencies never reach it.
TOOL := go tool -modfile=tools/go.mod
# The suites behind a build tag; go vet builds them so they cannot rot unrun.
TAGS := integration,e2e,release

.PHONY: build install test lint ci clean site site-unchecked site-clean deploy

# go generate builds the forecast WASM (internal/export/internal/wasmgen) and
# vendors the pages' map and chart libraries from node_modules
# (internal/export/internal/libsgen); without node_modules the site loads
# them from their CDN.
build:
	go generate ./internal/export
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o $(BINARY) ./cmd/pvmt

install: build
	@mkdir -p $(PREFIX)/bin
	install -m 0755 $(BINARY) $(PREFIX)/bin/$(BINARY)

# integration/ checks the real embedded forecast WASM, which go generate
# builds; unit tests run on fakes and pass without it.
test:
	go generate ./internal/export
	go test -race ./...

lint:
	$(TOOL) golangci-lint config verify
	$(TOOL) golangci-lint run

# The verify list CI's jobs run, as one command. The jsdom specs run inside
# go test once `npm ci` has installed node_modules, and skip without it.
ci: build
	$(TOOL) golangci-lint run
	go vet -tags $(TAGS) ./...
	go mod tidy -diff
	cd tools && go mod tidy -diff
	go test -race ./...
	$(TOOL) govulncheck ./...
	sh scripts/check-commit-msg_test.sh

clean:
	rm -f $(BINARY)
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
site:
	go generate ./internal/export
	$(SITE_PVMT) status --all --incomplete --exit-status
	$(SITE_PVMT) export -o "$(CURDIR)/$(SITE_DIR)" --clean

# make site without the data-completeness check.
site-unchecked:
	go generate ./internal/export
	$(SITE_PVMT) export -o "$(CURDIR)/$(SITE_DIR)" --clean

site-clean:
	rm -rf $(SITE_DIR)

# Publishes only a site built from the commit checked out (make site stamps
# VERSION into the page) that passes the rest of the check-site audit:
# per-city file sizes against their budgets, and the asset checks.
deploy:
	@st=$$(git status --porcelain) || exit 1; \
		test -z "$$st" || { git status --short; echo "commit, then rebuild with 'make site' before deploying"; exit 1; }
	@v=$$(git describe --tags --always) && test -n "$$v" && \
		go run ./cmd/pvmt check-site --built-by "$$v" $(SITE_DIR)
	@cd $(SITE_DIR) && \
		git init -q && \
		git remote add origin "$$(git -C .. remote get-url origin)" && \
		git add . && \
		git commit -q -m "Deploy site" && \
		git push -f origin HEAD:gh-pages && \
		rm -rf .git
	@echo "Deployed to gh-pages branch"
