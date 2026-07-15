# opsim dev entrypoints. See docs/IMPLEMENTATION_PLAN.md.
# Host tools installed via `go install` (kind, golangci-lint) live in ~/go/bin.
export PATH := $(HOME)/go/bin:$(PATH)
.PHONY: dev down logs test test-integration lint migrate scenario fmt

dev:                 ## Bring up the local stack (web, api, postgres, redis, gitea, registry)
	docker compose --profile images build
	docker compose up --build

down:                ## Stop the stack
	docker compose down

logs:                ## Tail api logs
	docker compose logs -f api

test:                ## Unit tests (fast, no Docker): Go (no integration tag) + frontend typecheck
	cd backend && go test ./...
	cd frontend && npm run -s typecheck && npm run -s test

test-integration:    ## Integration + scenario acceptance suite (needs Docker + Kind)
	cd backend && go test -tags integration ./...

lint:                ## Lint Go + frontend
	cd backend && golangci-lint run
	cd frontend && npm run -s lint

fmt:                 ## Format
	cd backend && gofmt -w . && goimports -w .
	cd frontend && npm run -s format

migrate:             ## Apply DB migrations (also runs automatically on api start)
	cd backend && go run ./cmd/api --migrate-only

# Scaffold a new scenario from the reference one (CONTRIBUTING.md).
# Usage: make scenario NAME=012-ingress-body-limit
scenario:
	@test -n "$(NAME)" || (echo "usage: make scenario NAME=NNN-slug" && exit 1)
	cp -r scenarios/001-checkout-crashloop scenarios/$(NAME)
	sed -i 's/001-checkout-crashloop/$(NAME)/g' scenarios/$(NAME)/scenario.yaml
	@echo "Created scenarios/$(NAME). Edit scenario.yaml (SCENARIO_SPEC.md §2), replace manifests/,"
	@echo "seed repo/, define probes, and put the intended fix in solution/ using the harness"
	@echo "convention (solution/*.yaml applied, solution/*.sh run, solution/repo-fix/<repo>/ committed)."
	@echo "Static-fault scenarios are picked up by TestCatalogAcceptance automatically — no test code."

# Run one scenario's acceptance test: make accept ID=002-image-pull
accept:
	@test -n "$(ID)" || (echo "usage: make accept ID=NNN-slug" && exit 1)
	cd backend && CATALOG_ONLY=$(ID) go test -tags integration -run TestCatalogAcceptance -v -timeout 30m ./internal/session/

help:
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | awk 'BEGIN{FS=":.*?## "}{printf "  %-18s %s\n",$$1,$$2}'
