#!/bin/bash
# =============================================================================
# Link19 S3 Sync Script
# Sync local backups to S3-compatible storage (AWS, Yandex Cloud, Selectel)
# =============================================================================
set -e

# Configuration from environment
BACKUP_ROOT="${BACKUP_PATH:-/mnt/backups}"
S3_BUCKET="${S3_BACKUP_BUCKET}"
S3_ENDPOINT="${S3_ENDPOINT:-https://storage.yandexcloud.net}"
LOG_FILE="$BACKUP_ROOT/backup.log"

# Logging function
log() {
    echo "[$(date '+%Y-%m-%d %H:%M:%S')] [S3-SYNC] $1" | tee -a "$LOG_FILE"
}

# Check if S3 is configured
if [ -z "$S3_BUCKET" ]; then
    log "S3_BACKUP_BUCKET not set, skipping S3 sync"
    exit 0
fi

# Check for AWS credentials
if [ -z "$AWS_ACCESS_KEY_ID" ] || [ -z "$AWS_SECRET_ACCESS_KEY" ]; then
    log "ERROR: AWS credentials not set (AWS_ACCESS_KEY_ID, AWS_SECRET_ACCESS_KEY)"
    exit 1
fi

# Check if AWS CLI is available
if ! command -v aws &> /dev/null; then
    log "AWS CLI not found, attempting to install..."

    # Try to install based on available package manager
    if command -v apt-get &> /dev/null; then
        apt-get update && apt-get install -y awscli
    elif command -v apk &> /dev/null; then
        apk add --no-cache aws-cli
    elif command -v yum &> /dev/null; then
        yum install -y awscli
    else
        log "ERROR: Cannot install AWS CLI - no supported package manager found"
        exit 1
    fi
fi

log "Starting S3 sync to $S3_BUCKET..."

# Configure AWS CLI for custom endpoint
AWS_ARGS="--endpoint-url $S3_ENDPOINT"

# Sync PostgreSQL backups
log "Syncing PostgreSQL backups..."
aws s3 sync "$BACKUP_ROOT/postgres" "s3://$S3_BUCKET/postgres/" \
    $AWS_ARGS \
    --exclude "*" \
    --include "*.gz" \
    --delete \
    2>&1 | while read line; do log "  $line"; done

# Sync Redis backups
log "Syncing Redis backups..."
aws s3 sync "$BACKUP_ROOT/redis" "s3://$S3_BUCKET/redis/" \
    $AWS_ARGS \
    --exclude "*" \
    --include "*.gz" \
    --delete \
    2>&1 | while read line; do log "  $line"; done

# Verify sync
log "Verifying S3 contents..."
PG_COUNT=$(aws s3 ls "s3://$S3_BUCKET/postgres/" $AWS_ARGS 2>/dev/null | grep -c ".gz$" || echo "0")
REDIS_COUNT=$(aws s3 ls "s3://$S3_BUCKET/redis/" $AWS_ARGS 2>/dev/null | grep -c ".gz$" || echo "0")

log "S3 sync complete!"
log "  PostgreSQL backups in S3: $PG_COUNT"
log "  Redis backups in S3: $REDIS_COUNT"

# Optional: List S3 contents
if [ "${S3_VERBOSE:-false}" = "true" ]; then
    log "S3 bucket contents:"
    aws s3 ls "s3://$S3_BUCKET/" $AWS_ARGS --recursive 2>/dev/null | while read line; do log "  $line"; done
fi
