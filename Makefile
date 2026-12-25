GO ?= go
GOLANGCI_LINT ?= golangci-lint

DIRECT_DEPS_TEMPLATE := {{if and (not .Main) (not .Indirect) (not .Replace)}}{{.Path}}{{end}}

# Resolve go-sphere modules straight from GitHub, bypassing the module proxy
# and its cached "@latest", which lags behind freshly pushed tags.
DIRECT_ORIGIN := GOPRIVATE=github.com/go-sphere/*

.DEFAULT_GOAL := check

# The example is a module of its own, so that the database drivers and ent stay
# out of the go.mod of this one. It always uses this checkout.
EXAMPLE := internal/example

# ent/ is a copy whose code does not pass go vet, which go test runs as well.
PACKAGES = $$($(GO) list ./... | grep -v '^github.com/go-sphere/protent/ent')

.PHONY: deps-update tidy tidy-check sync-ent check-ent fmt build test test-databases lint buf-check check verify breaking generate

deps-update:
	@set -e; for dir in . $(EXAMPLE); do \
		(cd $$dir; export GOWORK=off $(DIRECT_ORIGIN); \
		$(GO) mod tidy; \
		deps="$$($(GO) list -m -f '$(DIRECT_DEPS_TEMPLATE)' all)"; \
		if [ -n "$$deps" ]; then $(GO) get -u $$deps; fi; \
		$(GO) mod tidy); \
	done

tidy:
	GOWORK=off $(GO) mod tidy
	cd $(EXAMPLE) && GOWORK=off $(GO) mod tidy

# Non-mutating counterpart of tidy, for CI: fails if go.mod/go.sum are not
# what a consumer would resolve.
tidy-check:
	GOWORK=off $(GO) mod tidy -diff
	cd $(EXAMPLE) && GOWORK=off $(GO) mod tidy -diff

# Copies the dialect packages of ent into ent/. Without ENT_VERSION it copies
# the version in ent/VERSION again.
sync-ent:
	./scripts/sync-ent.sh $(ENT_VERSION)

# Fails if ent/ was edited by hand.
check-ent:
	./scripts/sync-ent.sh --check

fmt:
	$(GO) fmt ./...
	$(GOLANGCI_LINT) fmt --no-config --enable gofmt --enable goimports
	buf format -w

build:
	$(GO) build ./...
	cd $(EXAMPLE) && $(GO) build ./...

# SQLite only. test-databases runs the same contract tests on MySQL 8.4, MySQL
# 8.0 and MariaDB, and needs Docker.
test:
	$(GO) test -race $(PACKAGES)
	cd $(EXAMPLE) && $(GO) test -race .

test-databases:
	./scripts/test-databases.sh

lint:
	$(GOLANGCI_LINT) fmt --no-config --enable gofmt --enable goimports --diff
	$(GO) vet $(PACKAGES)
	$(GOLANGCI_LINT) run --no-config
	cd $(EXAMPLE) && $(GO) vet ./... && $(GOLANGCI_LINT) run --no-config
	$(MAKE) buf-check

# The proto module is the published artifact: lint it for style and compile it
# so a bad import or descriptor never reaches buf.build.
buf-check:
	buf lint
	buf build

check: tidy-check check-ent
	$(MAKE) lint
	$(MAKE) test

verify: check test-databases breaking

LATEST_TAG := $(shell git describe --tags --abbrev=0 2>/dev/null)

# Compares with the latest release. Before the first one there is nothing to
# compare with.
breaking:
ifeq ($(LATEST_TAG),)
	@echo "no release yet: nothing to compare the protos with"
else
	buf breaking . --against ".git#tag=$(LATEST_TAG)"
endif

# Does not publish the proto module.
generate:
	buf generate
	cd $(EXAMPLE) && $(GO) tool ent generate ./entdb/schema
	buf format -w
	buf lint
