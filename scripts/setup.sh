#!/bin/bash

# Link19 Setup Script
set -e

echo "🚀 Link19 Setup"
echo "===================="

# Check if Go is installed
if ! command -v go &> /dev/null; then
    echo "❌ Go is not installed. Please install Go 1.21 or higher."
    exit 1
fi

echo "✅ Go version: $(go version)"

# Check if Docker is installed
if ! command -v docker &> /dev/null; then
    echo "⚠️  Docker is not installed. Install Docker for containerized deployment."
else
    echo "✅ Docker version: $(docker --version)"
fi

# Check if .env file exists
if [ ! -f .env ]; then
    echo "📝 Creating .env file from .env.example..."
    cp .env.example .env
    echo "⚠️  Please edit .env file and add your configuration (especially TELEGRAM_BOT_TOKEN)"
else
    echo "✅ .env file exists"
fi

# Download Go dependencies
echo "📦 Downloading Go dependencies..."
go mod download
go mod tidy
echo "✅ Dependencies downloaded"

# Create bin directory
mkdir -p bin
echo "✅ Created bin directory"

# Build binaries
echo "🔨 Building binaries..."
make build
echo "✅ Build complete"

echo ""
echo "🎉 Setup complete!"
echo ""
echo "Next steps:"
echo "1. Edit .env file and add your TELEGRAM_BOT_TOKEN"
echo "2. Start PostgreSQL and Redis:"
echo "   docker-compose up postgres redis -d"
echo "3. Run migrations:"
echo "   make migrate"
echo "4. Start services:"
echo "   make run-api    # In one terminal"
echo "   make run-bot    # In another terminal"
echo ""
echo "Or use Docker Compose to run everything:"
echo "   make docker-up"
echo ""
