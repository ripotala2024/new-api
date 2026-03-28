FRONTEND_DIR = ./web
BACKEND_DIR = .
DOCS_DIR = ./docs-site

.PHONY: all build-frontend build-docs start-backend

all: build-frontend build-docs start-backend

build-frontend:
	@echo "Building frontend..."
	@cd $(FRONTEND_DIR) && bun install && DISABLE_ESLINT_PLUGIN='true' VITE_REACT_APP_VERSION=$(cat VERSION) bun run build

build-docs:
	@echo "Building docs site..."
	@cd $(DOCS_DIR) && bun install && bun run build

start-backend:
	@echo "Starting backend dev server..."
	@cd $(BACKEND_DIR) && go run main.go &
