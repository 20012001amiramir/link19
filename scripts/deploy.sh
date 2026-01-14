#!/bin/bash

# Link19 Deployment Script
set -e

echo "🚀 Link19 Deployment"
echo "========================="

# Check if .env file exists
if [ ! -f .env ]; then
    echo "❌ .env file not found. Please create .env file first."
    exit 1
fi

# Load environment variables
export $(cat .env | grep -v '^#' | xargs)

# Check required environment variables
if [ -z "$TELEGRAM_BOT_TOKEN" ]; then
    echo "❌ TELEGRAM_BOT_TOKEN is not set in .env file"
    exit 1
fi

echo "✅ Environment variables loaded"

# Build Docker images
echo "🔨 Building Docker images..."
docker-compose build

echo "✅ Docker images built"

# Stop existing services
echo "🛑 Stopping existing services..."
docker-compose down

# Start services
echo "🚀 Starting services..."
docker-compose up -d

# Wait for services to be healthy
echo "⏳ Waiting for services to be healthy..."
sleep 10

# Check service health
echo "🏥 Checking service health..."
curl -f http://localhost:8080/health || echo "⚠️  API health check failed"

echo ""
echo "✅ Deployment complete!"
echo ""
echo "Services running:"
echo "  - PostgreSQL: localhost:5432"
echo "  - Redis: localhost:6379"
echo "  - API: http://localhost:8080"
echo "  - Bot: Running"
echo ""
echo "Logs:"
echo "  docker-compose logs -f"
echo ""
