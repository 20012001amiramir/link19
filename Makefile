.PHONY: help build run test clean migrate docker-build docker-up docker-down

# Variables
APP_NAME=redirectpro
API_BIN=bin/api
BOT_BIN=bin/bot
MIGRATOR_BIN=bin/migrator

# Colors for output
BLUE=\033[0;34m
GREEN=\033[0;32m
NC=\033[0m # No Color

help: ## Show this help message
	@echo '$(BLUE)Link19 - URL Shortener$(NC)'
	@echo ''
	@echo 'Usage:'
	@echo '  make $(GREEN)<target>$(NC)'
	@echo ''
	@echo 'Targets:'
	@awk 'BEGIN {FS = ":.*?## "} /^[a-zA-Z_-]+:.*?## / {printf "  $(GREEN)%-15s$(NC) %s\n", $$1, $$2}' $(MAKEFILE_LIST)

build: ## Build all binaries
	@echo "$(BLUE)Building binaries...$(NC)"
	@mkdir -p bin
	@go build -o $(API_BIN) cmd/api/main.go
	@go build -o $(BOT_BIN) cmd/bot/main.go
	@go build -o $(MIGRATOR_BIN) cmd/migrator/main.go
	@echo "$(GREEN)Build complete!$(NC)"

run-api: build ## Run API service
	@echo "$(BLUE)Starting API service...$(NC)"
	@$(API_BIN)

run-bot: build ## Run Telegram bot
	@echo "$(BLUE)Starting Telegram bot...$(NC)"
	@$(BOT_BIN)

run-all: ## Run all services (requires multiple terminals)
	@echo "$(BLUE)Use docker-compose to run all services$(NC)"
	@echo "Run: make docker-up"

migrate: build ## Run database migrations
	@echo "$(BLUE)Running migrations...$(NC)"
	@$(MIGRATOR_BIN)
	@echo "$(GREEN)Migrations complete!$(NC)"

test: ## Run tests
	@echo "$(BLUE)Running tests...$(NC)"
	@go test -v ./...

clean: ## Clean build artifacts
	@echo "$(BLUE)Cleaning...$(NC)"
	@rm -rf bin/
	@rm -f $(APP_NAME)
	@echo "$(GREEN)Clean complete!$(NC)"

deps: ## Download dependencies
	@echo "$(BLUE)Downloading dependencies...$(NC)"
	@go mod download
	@go mod tidy
	@echo "$(GREEN)Dependencies updated!$(NC)"

fmt: ## Format code
	@echo "$(BLUE)Formatting code...$(NC)"
	@go fmt ./...
	@echo "$(GREEN)Formatting complete!$(NC)"

lint: ## Run linter
	@echo "$(BLUE)Running linter...$(NC)"
	@golangci-lint run || echo "golangci-lint not installed"

docker-build: ## Build Docker images
	@echo "$(BLUE)Building Docker images...$(NC)"
	@docker-compose build
	@echo "$(GREEN)Docker build complete!$(NC)"

docker-up: ## Start all services with Docker Compose
	@echo "$(BLUE)Starting services with Docker Compose...$(NC)"
	@docker-compose up -d
	@echo "$(GREEN)Services started!$(NC)"
	@echo "API: http://localhost:8080"
	@echo "Health: http://localhost:8080/health"

docker-down: ## Stop all Docker services
	@echo "$(BLUE)Stopping services...$(NC)"
	@docker-compose down
	@echo "$(GREEN)Services stopped!$(NC)"

docker-logs: ## Show Docker logs
	@docker-compose logs -f

docker-restart: docker-down docker-up ## Restart all Docker services

docker-clean: docker-down ## Clean Docker volumes and images
	@echo "$(BLUE)Cleaning Docker resources...$(NC)"
	@docker-compose down -v
	@docker system prune -f
	@echo "$(GREEN)Docker cleanup complete!$(NC)"

dev: ## Run in development mode (local)
	@echo "$(BLUE)Starting development environment...$(NC)"
	@docker-compose up postgres redis -d
	@sleep 3
	@make migrate
	@echo "$(GREEN)Development environment ready!$(NC)"
	@echo "Now run 'make run-api' and 'make run-bot' in separate terminals"

prod-deploy: ## Deploy to production (example)
	@echo "$(BLUE)Deploying to production...$(NC)"
	@echo "1. Build images: make docker-build"
	@echo "2. Push to registry: docker-compose push"
	@echo "3. Pull on server: docker-compose pull"
	@echo "4. Start services: make docker-up"

.DEFAULT_GOAL := help
