
# The rules behind these targets are in docs/go-guide.md, section 10.

# golangci-lint runs from a pinned version, so every machine and CI use the same one.
GOLANGCI_LINT = go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0

# Lint reports only lines changed since this ref, because 30 older findings remain
# (docs/go-guide-violations.md, group 12). `make lint LINT_BASE=` reports every line.
LINT_BASE ?= origin/main
LINT_NEW = $(if $(LINT_BASE),--new-from-merge-base=$(LINT_BASE),)

.PHONY: ci
ci: tidy lint test

.PHONY: test
test: test-go test-web test-sdk

# GOWORK=off pins these to the root module only. The repo root also hosts
# a go.work (for sdk/go dev ergonomics); in workspace mode ./... matches
# packages across every workspace module, which would silently pull
# sdk/go into the root module's fmt/vet/test — GOWORK=off keeps this
# target's behavior identical to before go.work existed.
.PHONY: test-go
test-go:
	GOWORK=off go fmt ./... && GOWORK=off go vet ./... && GOWORK=off go test -v -p=1 -race -cover ./...

# Fails when `go mod tidy` would change a go.mod or go.sum in either module.
.PHONY: tidy
tidy:
	GOWORK=off go mod tidy
	cd sdk/go && go mod tidy
	git diff --exit-code -- go.mod go.sum sdk/go/go.mod sdk/go/go.sum

.PHONY: lint
lint:
	GOWORK=off $(GOLANGCI_LINT) run $(LINT_NEW) ./...
	cd sdk/go && $(GOLANGCI_LINT) run --config ../../.golangci.yml $(LINT_NEW) ./...

# Advice only: Tiger's findings do not block a merge. Exits 127 when tiger is not installed.
.PHONY: tiger
tiger:
	@command -v tiger >/dev/null 2>&1 || { echo "tiger is not installed: go install github.com/kapetan-io/tiger/cmd/tiger@latest"; exit 127; }
	-GOWORK=off tiger check ./...
	-cd sdk/go && tiger check ./...

.PHONY: test-sdk
test-sdk:
	cd sdk/go && go test -race -cover ./...

# Runs only the Postgres integration tests against a real database. Set
# LEDGERLY_TEST_DSN to override the default disposable-container DSN.
.PHONY: test-postgres
test-postgres:
	LEDGERLY_TEST_DSN=$${LEDGERLY_TEST_DSN:-postgres://postgres:test@localhost:5433/postgres} \
		go test -v -p=1 ./internal/storage/postgres/...

# npm ci writes web/node_modules/.package-lock.json; use it as a stamp so
# deps are reinstalled when the lockfile changes, not only when node_modules
# is missing. `find -newer` keeps the check POSIX sh.
.PHONY: test-web
test-web:
	@if [ ! -f web/node_modules/.package-lock.json ] || \
		[ -n "$$(find web/package-lock.json -newer web/node_modules/.package-lock.json 2>/dev/null)" ]; then \
		npm --prefix web ci; \
	fi
	npm --prefix web run test:run

.PHONY: build-cli
build-cli:
	go build -o bin/ledgerly-cli ./cmd/ledgerly-cli

.PHONY: run
run:
	go run ./cmd/ledgerly/main.go

.PHONY: load-events
load-events:
	@echo "Loading events to server..."
	@TENANT_ID=$$(uuidgen | tr '[:upper:]' '[:lower:]'); \
	JWT_HEADER=$$(printf '{"alg":"RS256","typ":"JWT"}' | base64 | tr -d '=' | tr '/+' '_-'); \
	JWT_PAYLOAD=$$(printf '{"tenant_id":"%s","sub":"test-user","iat":%d,"exp":%d}' "$$TENANT_ID" $$(date +%s) $$((($$(date +%s)+3600))) | base64 | tr -d '=' | tr '/+' '_-'); \
	JWT_SIGNATURE=$$(printf 'dummy-signature' | base64 | tr -d '=' | tr '/+' '_-'); \
	JWT_TOKEN="$$JWT_HEADER.$$JWT_PAYLOAD.$$JWT_SIGNATURE"; \
	echo "Using Tenant ID: $$TENANT_ID"; \
	echo "JWT Token: $$JWT_TOKEN"; \
	echo "Payload: $$(printf '{"tenant_id":"%s","sub":"test-user","iat":%d,"exp":%d}' "$$TENANT_ID" $$(date +%s) $$((($$(date +%s)+3600))))"; \
	for i in 1 2 3 4 5; do \
		echo "Creating event $$i..."; \
		curl -vvvv -X POST http://localhost:8080/v1/events \
			-H "Authorization: Bearer $$JWT_TOKEN" \
			-H "Content-Type: application/json" \
			-d "{\"occurred-at\":\"$$(date -u +%Y-%m-%dT%H:%M:%SZ)\",\"action\":\"project.create\",\"actor\":{\"id\":\"user$$i\",\"type\":\"user\"},\"resource\":{\"type\":\"project\",\"id\":\"proj$$i\"}}"; \
		echo ""; \
	done; \
	echo "$$TENANT_ID" > .tenant_id

.PHONY: export-events
export-events:
	@echo "Exporting events from server..."
	@if [ ! -f .tenant_id ]; then \
		echo "Error: No tenant ID found. Run 'make load-events' first."; \
		exit 1; \
	fi; \
	TENANT_ID=$$(cat .tenant_id); \
	JWT_HEADER=$$(printf '{"alg":"RS256","typ":"JWT"}' | base64 | tr -d '=' | tr '/+' '_-'); \
	JWT_PAYLOAD=$$(printf '{"tenant_id":"%s","sub":"test-user","iat":%d,"exp":%d}' "$$TENANT_ID" $$(date +%s) $$((($$(date +%s)+3600))) | base64 | tr -d '=' | tr '/+' '_-'); \
	JWT_SIGNATURE=$$(printf 'dummy-signature' | base64 | tr -d '=' | tr '/+' '_-'); \
	JWT_TOKEN="$$JWT_HEADER.$$JWT_PAYLOAD.$$JWT_SIGNATURE"; \
	echo "Exporting events for Tenant ID: $$TENANT_ID"; \
	curl -vvvv -X GET http://localhost:8080/v1/export \
		-H "Authorization: Bearer $$JWT_TOKEN" \
		-s | jq . > export.json; \
	echo ""; \
	echo "Events exported to export.json"