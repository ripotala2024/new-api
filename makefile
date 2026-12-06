WEB_DIR = ./web
API_DIR = .
DOCS_DIR = ./docs-site
# 单前端后只需一个端口：classic 已随上游删除，DEV_WEB_CLASSIC_PORT 不再有用。
DEV_WEB_PORT ?= 5173
DEV_COMPOSE_FILE = docker-compose.dev.yml
DEV_COMPOSE = docker compose --env-file .env.local -f $(DEV_COMPOSE_FILE)
DEV_POSTGRES_SERVICE = postgres
DEV_API_SERVICE = new-api
DEV_POSTGRES_DB = new-api
DEV_POSTGRES_USER = root
DEV_SQLITE_PATH ?= one-api.db

# 去掉 build-web-classic / dev-web-classic（classic 已下线，无对应 target 体），
# 保留我方 build-docs 与 benchmark-* 系列，并取上游新增的 test。
.PHONY: all build-web build-all-web build-docs start-api dev dev-api dev-api-rebuild dev-web reset-setup test benchmark-build benchmark-test benchmark-it benchmark-lint

all: build-all-web build-docs start-api

build-web:
	@echo "Building web frontend..."
	@cd $(WEB_DIR) && bun install --frozen-lockfile
	@cd $(WEB_DIR) && DISABLE_ESLINT_PLUGIN='true' VITE_REACT_APP_VERSION=$$(cat ../VERSION) bun run build

build-all-web: build-web

build-docs:
	@echo "Building docs site..."
	@cd $(DOCS_DIR) && bun install && bun run build

start-api:
	@echo "Starting api dev server..."
	@cd $(API_DIR) && go run main.go &

dev-api:
	@echo "Starting api services (docker)..."
	@./dev.sh init-env
	@$(DEV_COMPOSE) up -d

dev-api-rebuild:
	@echo "Rebuilding and starting api service (docker)..."
	@./dev.sh init-env
	@$(DEV_COMPOSE) up -d --build $(DEV_API_SERVICE)

dev-web:
	@echo "Starting web frontend dev server..."
	@echo "Web frontend: http://localhost:$(DEV_WEB_PORT)"
	@cd $(WEB_DIR) && bun install
	@cd $(WEB_DIR) && bun run dev -- --host 0.0.0.0 --port $(DEV_WEB_PORT)

dev: dev-api dev-web

# The main package embeds the ignored web/dist output and is covered after build-web.
test:
	@echo "Testing root Go module..."
	@root_module=$$(GOWORK=off go list -m); \
		root_packages=$$(GOWORK=off go list -e ./... | grep -vxF "$$root_module"); \
		GOWORK=off go test $$root_packages
	@echo "Testing relaykit Go module..."
	@cd relaykit && GOWORK=off go test ./...
	@echo "Testing tokenkit Go module..."
	@cd tokenkit && GOWORK=off go test ./...
	@echo "Testing pluginkit Go module..."
	@cd pluginkit && GOWORK=off go test ./...

reset-setup:
	@echo "Resetting local setup wizard state..."
	@if [ -f .env.local ] && $(DEV_COMPOSE) ps --services --status running | grep -qx "$(DEV_POSTGRES_SERVICE)"; then \
		echo "Detected running docker dev PostgreSQL. Removing setup record and root users..."; \
		$(DEV_COMPOSE) exec -T $(DEV_POSTGRES_SERVICE) \
			psql -U $(DEV_POSTGRES_USER) -d $(DEV_POSTGRES_DB) \
			-c 'DELETE FROM setups;' \
			-c 'DELETE FROM users WHERE role = 100;' \
			-c "DELETE FROM options WHERE key IN ('SelfUseModeEnabled', 'DemoSiteEnabled');"; \
		echo "Restarting docker dev api so setup status is recalculated..."; \
		$(DEV_COMPOSE) restart $(DEV_API_SERVICE); \
	elif db_path="$${SQLITE_PATH:-$(DEV_SQLITE_PATH)}"; db_path="$${db_path%%\?*}"; [ -f "$$db_path" ]; then \
		db_path="$${SQLITE_PATH:-$(DEV_SQLITE_PATH)}"; \
		db_path="$${db_path%%\?*}"; \
		echo "Detected local SQLite database: $$db_path"; \
		sqlite3 "$$db_path" \
			"DELETE FROM setups; DELETE FROM users WHERE role = 100; DELETE FROM options WHERE key IN ('SelfUseModeEnabled', 'DemoSiteEnabled');"; \
		echo "SQLite setup state reset. Restart the local api process before testing the setup wizard."; \
	else \
		echo "No running docker dev PostgreSQL or local SQLite database found."; \
		echo "Start the dev stack with 'make dev-api', or set SQLITE_PATH/DEV_SQLITE_PATH to your local SQLite database."; \
		exit 1; \
	fi

# === benchmark token 压测小应用 ===
BENCH_BIN ?= ./benchmark/bin/benchmark

benchmark-build:
	@mkdir -p $(dir $(BENCH_BIN))
	@go build -o $(BENCH_BIN) ./benchmark/cmd/benchmark
	@echo "built $(BENCH_BIN)"

benchmark-test:
	@go test ./benchmark/...

benchmark-it:
	@go test -tags=integration ./benchmark/cmd/benchmark/...

benchmark-lint:
	@go build -o /tmp/benchmark-lint ./benchmark/cmd/benchmark
	@/tmp/benchmark-lint prompts lint --dir ./benchmark/prompts --corpus ./benchmark/corpus/chunks.txt
