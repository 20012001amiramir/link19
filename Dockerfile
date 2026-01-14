# Multi-stage build for Go applications
FROM golang:1.24-alpine AS builder

# Install build dependencies
RUN apk add --no-cache git ca-certificates

# Set working directory
WORKDIR /app

# Copy go mod files
COPY go.mod ./

# Generate go.sum and download dependencies
RUN go mod tidy && go mod download

# Copy source code
COPY . .

# Build API service
RUN CGO_ENABLED=0 GOOS=linux go build -a -installsuffix cgo -o api cmd/api/main.go

# Build Bot service
RUN CGO_ENABLED=0 GOOS=linux go build -a -installsuffix cgo -o bot cmd/bot/main.go

# Build Migrator
RUN CGO_ENABLED=0 GOOS=linux go build -a -installsuffix cgo -o migrator cmd/migrator/main.go

# Final stage - API
FROM alpine:latest AS api
RUN apk --no-cache add ca-certificates git docker-cli docker-cli-compose bash \
    && git config --global --add safe.directory /app/project
WORKDIR /root/
COPY --from=builder /app/api .
COPY --from=builder /app/migrations ./migrations
EXPOSE 8080
CMD ["./api"]

# Final stage - Bot
FROM alpine:latest AS bot
RUN apk --no-cache add ca-certificates
WORKDIR /root/
COPY --from=builder /app/bot .
COPY --from=builder /app/migrations ./migrations
CMD ["./bot"]

# Final stage - Migrator
FROM alpine:latest AS migrator
RUN apk --no-cache add ca-certificates
WORKDIR /root/
COPY --from=builder /app/migrator .
COPY --from=builder /app/migrations ./migrations
CMD ["./migrator"]
