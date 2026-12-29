GO ?= go
GOLANGCI_LINT ?= golangci-lint

# Build against the versions in go.mod, not a surrounding go.work.
export GOWORK := off

# The nested modules keep the database drivers and ent out of the go.mod of this
# one. They always use this checkout.
MODULES := . internal/integration examples/shop

# ent/ is a copy whose code does not pass go vet, which go test runs as well.
PACKAGES = $$($(GO) list ./... | grep -v '^github.com/go-sphere/protent/ent')

.DEFAULT_GOAL := check

.PHONY: deps-update tidy tidy-check sync-ent check-ent test-ent fmt build test test-databases lint buf-check api-compat check verify breaking generate

# Runs a command in every module and stops at the first failure.
define each
@set -e; for dir in $(MODULES); do \
	echo "==> $$dir: $@"; \
	(cd $$dir && $(1)); \
done
endef

# GOPRIVATE skips the module proxy, which lags behind freshly pushed tags.
deps-update: export GOPRIVATE := github.com/go-sphere/*
deps-update:
	$(call each,$(GO) mod tidy && $(GO) list -m -f '{{if not (or .Main .Indirect .Replace)}}{{.Path}}{{end}}' all | xargs -r $(GO) get -u && $(GO) mod tidy)

tidy:
	$(call each,$(GO) mod tidy)

# Changes nothing: fails if a go.mod or go.sum is not tidy.
tidy-check:
	$(call each,$(GO) mod tidy -diff)

# Copies the dialect packages of ent into ent/. Without ENT_VERSION it copies
# the version in ent/VERSION again.
sync-ent:
	./scripts/sync-ent.sh $(ENT_VERSION)

# Runs the tests of ent on the copy, which has fixes and another version of atlas.
test-ent:
	./scripts/sync-ent.sh --test

# Fails if ent/ was edited by hand.
check-ent:
	./scripts/sync-ent.sh --check

fmt:
	$(call each,$(GOLANGCI_LINT) fmt --no-config --enable gofmt --enable goimports)
	buf format -w

build:
	$(call each,$(GO) build ./...)

# SQLite only. test-databases runs the tests of the nested modules on MySQL 8.4, MySQL
# 8.0, MariaDB and PostgreSQL, and needs Docker.
test:
	$(call each,$(GO) test -race $(PACKAGES))

test-databases:
	./scripts/test-databases.sh

lint: buf-check
	$(call each,$(GOLANGCI_LINT) fmt --no-config --enable gofmt --enable goimports --diff && \
		$(GO) vet $(PACKAGES) && \
		$(GOLANGCI_LINT) run --no-config)

# The proto module is the published artifact: lint it for style and compile it
# so a bad import or descriptor never reaches buf.build.
buf-check:
	buf lint
	buf build

api-compat:
	./scripts/check-api-compat.sh

check: tidy-check check-ent lint test

verify: check api-compat test-ent test-databases breaking

LATEST_TAG := $(shell git describe --tags --abbrev=0 2>/dev/null)

# Compares the published module with its latest release. Before the first one there
# is nothing to compare with.
breaking:
ifeq ($(LATEST_TAG),)
	@echo "no release yet: nothing to compare the protos with"
else
	buf breaking proto --against ".git#tag=$(LATEST_TAG),subdir=proto"
endif

# Does not publish the proto module.
generate:
	buf generate
	cd internal/integration && $(GO) tool ent generate ./entdb/schema
	cd internal/integration && $(GO) test -run TestEnt2Protent . -update
	cd examples/shop && buf generate
	buf format -w
	buf lint
