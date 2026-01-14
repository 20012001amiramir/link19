#!/bin/bash
# =============================================================================
# Link19 AAA Backup Script
# PostgreSQL + Redis backup with rotation
# =============================================================================
set -e

# Configuration
BACKUP_ROOT="${BACKUP_PATH:-/mnt/backups}"
PG_BACKUP_DIR="$BACKUP_ROOT/postgres"
REDIS_BACKUP_DIR="$BACKUP_ROOT/redis"
LOG_FILE="$BACKUP_ROOT/backup.log"
DATE=$(date +%Y%m%d-%H%M%S)
DAY_OF_WEEK=$(date +%u)  # 1=Monday, 7=Sunday

# Container names (from docker-compose.yml)
PG_CONTAINER="redirectpro-postgres"
REDIS_CONTAINER="redirectpro-redis"

# PostgreSQL connection (from docker-compose.yml)
PG_USER="redirectpro"
PG_DB="redirectpro"

# Retention settings
DAILY_RETENTION_DAYS="${BACKUP_RETENTION_DAYS:-7}"
WEEKLY_RETENTION_DAYS="${BACKUP_RETENTION_WEEKS:-28}"

# Logging function
log() {
    echo "[$(date '+%Y-%m-%d %H:%M:%S')] $1" | tee -a "$LOG_FILE"
}

# Error handler
error_exit() {
    log "ERROR: $1"
    exit 1
}

# Create backup directories
mkdir -p "$PG_BACKUP_DIR" "$REDIS_BACKUP_DIR"

log "=========================================="
log "Starting RedirectPro backup"
log "=========================================="

# Check if containers are running
if ! docker ps --format '{{.Names}}' | grep -q "^${PG_CONTAINER}$"; then
    error_exit "PostgreSQL container $PG_CONTAINER is not running"
fi

if ! docker ps --format '{{.Names}}' | grep -q "^${REDIS_CONTAINER}$"; then
    error_exit "Redis container $REDIS_CONTAINER is not running"
fi

# =============================================================================
# PostgreSQL Backup
# =============================================================================
log "Starting PostgreSQL backup..."

PG_BACKUP_FILE="$PG_BACKUP_DIR/backup_$DATE.dump"

# Run pg_dump inside container
docker exec "$PG_CONTAINER" pg_dump \
    -U "$PG_USER" \
    -d "$PG_DB" \
    -F c \
    --clean \
    --if-exists \
    > "$PG_BACKUP_FILE" || error_exit "PostgreSQL backup failed"

# Compress backup
gzip -f "$PG_BACKUP_FILE" || error_exit "PostgreSQL compression failed"
PG_SIZE=$(du -h "${PG_BACKUP_FILE}.gz" | cut -f1)
log "PostgreSQL backup complete: backup_$DATE.dump.gz ($PG_SIZE)"

# =============================================================================
# Redis Backup
# =============================================================================
log "Starting Redis backup..."

# Trigger BGSAVE in Redis
docker exec "$REDIS_CONTAINER" redis-cli BGSAVE > /dev/null

# Wait for BGSAVE to complete (max 60 seconds)
WAIT_COUNT=0
while [ $WAIT_COUNT -lt 60 ]; do
    LASTSAVE=$(docker exec "$REDIS_CONTAINER" redis-cli LASTSAVE 2>/dev/null | tr -d '\r')
    sleep 1
    NEW_LASTSAVE=$(docker exec "$REDIS_CONTAINER" redis-cli LASTSAVE 2>/dev/null | tr -d '\r')
    if [ "$LASTSAVE" != "$NEW_LASTSAVE" ]; then
        break
    fi
    # Check if BGSAVE is in progress
    BG_STATUS=$(docker exec "$REDIS_CONTAINER" redis-cli INFO persistence 2>/dev/null | grep "rdb_bgsave_in_progress" | tr -d '\r')
    if echo "$BG_STATUS" | grep -q "rdb_bgsave_in_progress:0"; then
        break
    fi
    WAIT_COUNT=$((WAIT_COUNT + 1))
done

# Copy dump.rdb from container
REDIS_BACKUP_FILE="$REDIS_BACKUP_DIR/dump_$DATE.rdb"
docker cp "$REDIS_CONTAINER:/data/dump.rdb" "$REDIS_BACKUP_FILE" 2>/dev/null || {
    log "WARNING: Redis dump.rdb not found (empty database?)"
    touch "$REDIS_BACKUP_FILE"
}

# Compress backup
gzip -f "$REDIS_BACKUP_FILE" || error_exit "Redis compression failed"
REDIS_SIZE=$(du -h "${REDIS_BACKUP_FILE}.gz" | cut -f1)
log "Redis backup complete: dump_$DATE.rdb.gz ($REDIS_SIZE)"

# =============================================================================
# Weekly Backup (Sundays)
# =============================================================================
if [ "$DAY_OF_WEEK" -eq 7 ]; then
    log "Creating weekly backup (Sunday)..."
    WEEKLY_DATE=$(date +%Y%m%d)
    cp "${PG_BACKUP_FILE}.gz" "$PG_BACKUP_DIR/weekly_${WEEKLY_DATE}.dump.gz"
    cp "${REDIS_BACKUP_FILE}.gz" "$REDIS_BACKUP_DIR/weekly_${WEEKLY_DATE}.rdb.gz"
    log "Weekly backup created: weekly_$WEEKLY_DATE"
fi

# =============================================================================
# Rotation: Clean Old Backups
# =============================================================================
log "Cleaning old backups (daily: ${DAILY_RETENTION_DAYS}d, weekly: ${WEEKLY_RETENTION_DAYS}d)..."

# Remove daily backups older than retention days
find "$PG_BACKUP_DIR" -name "backup_*.dump.gz" -mtime +$DAILY_RETENTION_DAYS -delete 2>/dev/null || true
find "$REDIS_BACKUP_DIR" -name "dump_*.rdb.gz" -mtime +$DAILY_RETENTION_DAYS -delete 2>/dev/null || true

# Remove weekly backups older than weekly retention
find "$PG_BACKUP_DIR" -name "weekly_*.dump.gz" -mtime +$WEEKLY_RETENTION_DAYS -delete 2>/dev/null || true
find "$REDIS_BACKUP_DIR" -name "weekly_*.rdb.gz" -mtime +$WEEKLY_RETENTION_DAYS -delete 2>/dev/null || true

# =============================================================================
# S3 Sync (if configured)
# =============================================================================
if [ -n "${S3_BACKUP_BUCKET}" ]; then
    log "Syncing backups to S3..."
    SCRIPT_DIR="$(dirname "$0")"
    if [ -x "$SCRIPT_DIR/sync-s3.sh" ]; then
        "$SCRIPT_DIR/sync-s3.sh" || log "WARNING: S3 sync failed"
    else
        log "WARNING: sync-s3.sh not found or not executable"
    fi
fi

# =============================================================================
# Summary
# =============================================================================
log "=========================================="
log "Backup complete!"
log "PostgreSQL: ${PG_BACKUP_FILE}.gz ($PG_SIZE)"
log "Redis: ${REDIS_BACKUP_FILE}.gz ($REDIS_SIZE)"
log ""
log "Current backups:"
log "PostgreSQL:"
ls -lh "$PG_BACKUP_DIR"/*.gz 2>/dev/null | tail -10 | while read line; do log "  $line"; done
log "Redis:"
ls -lh "$REDIS_BACKUP_DIR"/*.gz 2>/dev/null | tail -10 | while read line; do log "  $line"; done
log "=========================================="
