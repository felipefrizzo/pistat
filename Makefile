VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

# The Pi 3B+ this was built for runs a 64-bit userland; armv7 covers older
# boards and 32-bit installs.
PLATFORMS := linux/arm64 linux/arm linux/amd64

.PHONY: all
all: ui build

.PHONY: ui
ui: ## bundle the front-end into web/dist
	go run ./web/bundler

.PHONY: ui-dev
ui-dev: ## bundle the front-end unminified, with source maps
	go run ./web/bundler -dev

.PHONY: build
build: ## build for the host
	CGO_ENABLED=0 go build -trimpath -ldflags '$(LDFLAGS)' -o bin/pistat ./cmd/pistat

.PHONY: cross
cross: ## build every release platform into dist/
	@for platform in $(PLATFORMS); do \
		os=$${platform%/*}; arch=$${platform#*/}; \
		echo "building $$os/$$arch"; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch \
			go build -trimpath -ldflags '$(LDFLAGS)' \
			-o dist/pistat_$${os}_$${arch}/pistat ./cmd/pistat || exit 1; \
	done

.PHONY: test
test: ## run the test suite
	go test ./...

.PHONY: check
check: ## everything CI runs
	@unformatted=$$(gofmt -l .); \
	if [ -n "$$unformatted" ]; then \
		printf 'gofmt needed:\n%s\n' "$$unformatted" >&2; \
		exit 1; \
	fi
	go vet ./...
	golangci-lint run ./...
	go test ./...

.PHONY: lint
lint: ## run golangci-lint
	golangci-lint run ./...

.PHONY: run
run: ui build ## run against the live host
	./bin/pistat -config ./pistat.toml

.PHONY: run-fixture
run-fixture: ui build ## run against a captured fixture tree, for UI work off-target
	./bin/pistat -config ./pistat.toml -root internal/collector/testdata/pi3bplus/tree

.PHONY: vendor-web
vendor-web: ## re-fetch the committed front-end dependencies
	./scripts/vendor-web-deps.sh

.PHONY: clean
clean:
	rm -rf bin dist web/dist

.PHONY: help
help:
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) \
		| awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-14s\033[0m %s\n", $$1, $$2}'
