# =============================================================================
# fm Makefile
# =============================================================================
APP_NAME=fm

# Set GOBIN so binaries install to ./bin during `go install`.
export GOBIN := $(shell pwd)/bin

.PHONY: help
help: ## print make targets
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | sort | awk 'BEGIN {FS = ":.*?## "}; {printf "\033[36m%-30s\033[0m %s\n", $$1, $$2}'

.PHONY: install
install: ## install tools and dependencies
	# Installing golangci-lint to the ./bin folder.
	GOBIN=${GOBIN} go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.14.0
	# Configuring git hooks path
	git config core.hooksPath .githooks

.PHONY: build
build: ## Build the CLI binary
	@go build -o bin/${APP_NAME} ./cmd/${APP_NAME}/

.PHONY: run
run: build ## Build and run
	./bin/${APP_NAME}

.PHONY: watch
watch: ## Build and watch for changes (requires air)
	air

.PHONY: test
test: ## Run all tests
	go test ./...

.PHONY: lint
lint: ## Run golangci-lint
	./bin/golangci-lint run ./...

.PHONY: fmt
fmt: ## Apply the golangci-lint formatters (gci, gofmt, gofumpt, goimports)
	./bin/golangci-lint fmt ./...

.PHONY: tidy
tidy: ## Run go mod tidy
	go mod tidy

.PHONY: clean
clean: ## Remove build artifacts
	rm -rf bin/
