# Targets a contributor needs. `make` alone runs what CI runs on every pull
# request, apart from the acceptance tests.

SHELL        := /bin/bash
BINARY       := terraform-provider-watchfor
VERSION      ?= dev
ACC_PARALLEL ?= 4
ACC_TIMEOUT  ?= 90m
GOBIN        := $(shell go env GOPATH)/bin

default: fmt lint test build

.PHONY: build
build: ## Build the provider binary.
	go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o $(BINARY) .

.PHONY: install
install: ## Install the provider into GOBIN, for use with a dev_overrides block (see CONTRIBUTING.md).
	go install -trimpath -ldflags "-s -w -X main.version=$(VERSION)" .
	@echo "installed $(GOBIN)/$(BINARY)"

.PHONY: fmt
fmt: ## Format Go code and Terraform examples.
	gofmt -s -w .
	terraform fmt -recursive examples internal/e2e/testdata

.PHONY: lint
lint: ## Static checks: go vet and golangci-lint.
	go vet ./...
	golangci-lint run ./...

.PHONY: test
test: ## Unit tests with the race detector. No Terraform, no API, no network.
	go test -race -count=1 ./...

.PHONY: testacc
testacc: ## Acceptance and end-to-end tests against a real, non-production API. Needs WATCHFOR_API_URL and WATCHFOR_API_KEY; TF_ACC_TERRAFORM_PATH selects the CLI.
	TF_ACC=1 go test -count=1 -p 1 -timeout $(ACC_TIMEOUT) -parallel $(ACC_PARALLEL) ./internal/provider/... ./internal/e2e/... $(TESTARGS)

.PHONY: sweep
sweep: ## Delete what interrupted acceptance tests left behind: objects named tf-acc-* older than two hours (WATCHFOR_SWEEP_MIN_AGE=0: all of them).
	@echo "Deleting objects whose name starts with tf-acc- in the organization of WATCHFOR_API_KEY."
	go test ./internal/provider -v -sweep=all -timeout 15m

.PHONY: generate
generate: ## Regenerate everything derived from the catalog snapshot: typed monitor settings, guides, docs/. Offline.
	go run ./internal/monitortype/gen
	go run ./internal/docsgen
	terraform fmt -recursive examples internal/e2e/testdata
	cd tools && go run github.com/hashicorp/terraform-plugin-docs/cmd/tfplugindocs generate --provider-dir .. --provider-name watchfor --rendered-provider-name WatchFor

.PHONY: docs
docs: generate ## Regenerate and validate the documentation.
	cd tools && go run github.com/hashicorp/terraform-plugin-docs/cmd/tfplugindocs validate --provider-dir .. --provider-name watchfor

.PHONY: catalog
catalog: ## Refresh the catalog snapshot from WATCHFOR_CATALOG_URL (default: the production API), then regenerate.
	go generate ./internal/catalog/...
	$(MAKE) generate

.PHONY: check-generated
check-generated: generate ## Fail when generated files are not up to date.
	@git diff --exit-code -- docs internal/monitortype/types_gen.go templates/guides templates/resources examples || \
		(echo; echo "Generated files are out of date. Run 'make generate' and commit the result."; exit 1)

.PHONY: vulncheck
vulncheck: ## Known vulnerabilities in the dependencies and in the Go standard library the provider is built with (govulncheck, pinned in tools/).
	cd tools && go run golang.org/x/vuln/cmd/govulncheck -C .. ./...

.PHONY: validate-examples
validate-examples: build ## terraform validate on every example, with the binary just built.
	./scripts/validate-examples.sh

.PHONY: release-check
release-check: ## Check the GoReleaser configuration and build a local snapshot (no signing, no publishing).
	goreleaser check
	goreleaser release --snapshot --clean --skip=sign,sbom

.PHONY: help
help: ## Show this help.
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*## "}; {printf "  %-18s %s\n", $$1, $$2}'
