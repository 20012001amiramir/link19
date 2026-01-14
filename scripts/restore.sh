#!/bin/bash
# =============================================================================
# Link19 Restore Script
# Restore PostgreSQL and/or Redis from backup
# =============================================================================
set -e

# Configuration
BACKUP_ROOT="${BACKUP_PATH:-/mnt/backups}"
PG_BACKUP_DIR="$BACKUP_ROOT/postgres"
REDIS_BACKUP_DIR="$BACKUP_ROOT/redis"

# Container names
PG_CONTAINER="redirectpro-postgres"
REDIS_CONTAINER="redirectpro-redis"
API_CONTAINER="redirectpro-api"
BOT_CONTAINER="redirectpro-bot"

# PostgreSQL connection
PG_USER="redirectpro"
PG_DB="redirectpro"

# Colors for output
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
NC='\033[0m' # No Color

log() {
    echo -e "${GREEN}[$(date '+%Y-%m-%d %H:%M:%S')]${NC} $1"
}

warn() {
    echo -e "${YELLOW}[WARNING]${NC} $1"
}

error() {
    echo -e "${RED}[ERROR]${NC} $1"
    exit 1
}

# Show usage
usage() {
    echo "Usage: $0 [options]"
    echo ""
    echo "Options:"
    echo "  --pg <file>      Restore PostgreSQL from backup file (.dump.gz)"
    echo "  --redis <file>   Restore Redis from backup file (.rdb.gz)"
    echo "  --list           List available backups"
    echo "  --latest         Restore from latest backups"
    echo "  --help           Show this help message"
    echo ""
    echo "Examples:"
    echo "  $0 --list"
    echo "  $0 --latest"
    echo "  $0 --pg /mnt/backups/postgres/backup_20260112-020000.dump.gz"
    echo "  $0 --pg /mnt/backups/postgres/backup_20260112-020000.dump.gz --redis /mnt/backups/redis/dump_20260112-020000.rdb.gz"
    exit 0
}

# List available backups
list_backups() {
    echo ""
    echo "=== PostgreSQL Backups ==="
    if [ -d "$PG_BACKUP_DIR" ]; then
        ls -lh "$PG_BACKUP_DIR"/*.gz 2>/dev/null | awk '{print "  " $NF " (" $5 ")"}'
        if [ $? -ne 0 ]; then
            echo "  (no backups found)"
        fi
    else
        echo "  (backup directory not found)"
    fi

    echo ""
    echo "=== Redis Backups ==="
    if [ -d "$REDIS_BACKUP_DIR" ]; then
        ls -lh "$REDIS_BACKUP_DIR"/*.gz 2>/dev/null | awk '{print "  " $NF " (" $5 ")"}'
        if [ $? -ne 0 ]; then
            echo "  (no backups found)"
        fi
    else
        echo "  (backup directory not found)"
    fi
    echo ""
    exit 0
}

# Get latest backup file
get_latest() {
    local dir=$1
    local pattern=$2
    ls -t "$dir"/$pattern 2>/dev/null | head -1
}

# Restore PostgreSQL
restore_postgres() {
    local backup_file=$1

    if [ ! -f "$backup_file" ]; then
        error "PostgreSQL backup file not found: $backup_file"
    fi

    log "Restoring PostgreSQL from: $backup_file"

    # Stop services that use the database
    log "Stopping API and Bot services..."
    docker stop "$API_CONTAINER" "$BOT_CONTAINER" 2>/dev/null || true
    sleep 2

    # Create temporary file for decompressed dump
    TEMP_DUMP=$(mktemp)

    # Decompress backup
    log "Decompressing backup..."
    gunzip -c "$backup_file" > "$TEMP_DUMP"

    # Restore using pg_restore
    log "Restoring database..."
    cat "$TEMP_DUMP" | docker exec -i "$PG_CONTAINER" pg_restore \
        -U "$PG_USER" \
        -d "$PG_DB" \
        --clean \
        --if-exists \
        --no-owner \
        --no-privileges \
        2>&1 | grep -v "ERROR:  role" | grep -v "WARNING:" || true

    # Cleanup temp file
    rm -f "$TEMP_DUMP"

    # Restart services
    log "Restarting API and Bot services..."
    docker start "$API_CONTAINER" "$BOT_CONTAINER" 2>/dev/null || true

    log "PostgreSQL restore complete!"
}

# Restore Redis
restore_redis() {
    local backup_file=$1

    if [ ! -f "$backup_file" ]; then
        error "Redis backup file not found: $backup_file"
    fi

    log "Restoring Redis from: $backup_file"

    # Stop Redis to replace dump.rdb
    log "Stopping Redis..."
    docker stop "$REDIS_CONTAINER"

    # Get volume path
    REDIS_VOLUME=$(docker volume inspect redirectpro_redis_data --format '{{ .Mountpoint }}' 2>/dev/null || echo "/var/lib/docker/volumes/redirectpro_redis_data/_data")

    # Decompress and copy dump.rdb
    log "Restoring dump.rdb..."
    gunzip -c "$backup_file" > "$REDIS_VOLUME/dump.rdb"

    # Start Redis
    log "Starting Redis..."
    docker start "$REDIS_CONTAINER"
    sleep 2

    # Verify Redis is running
    if docker exec "$REDIS_CONTAINER" redis-cli ping | grep -q "PONG"; then
        log "Redis restore complete!"
    else
        error "Redis failed to start after restore"
    fi
}

# Parse arguments
PG_FILE=""
REDIS_FILE=""
DO_LIST=false
DO_LATEST=false

if [ $# -eq 0 ]; then
    usage
fi

while [ $# -gt 0 ]; do
    case "$1" in
        --pg)
            PG_FILE="$2"
            shift 2
            ;;
        --redis)
            REDIS_FILE="$2"
            shift 2
            ;;
        --list)
            DO_LIST=true
            shift
            ;;
        --latest)
            DO_LATEST=true
            shift
            ;;
        --help)
            usage
            ;;
        *)
            error "Unknown option: $1"
            ;;
    esac
done

# Handle --list
if [ "$DO_LIST" = true ]; then
    list_backups
fi

# Handle --latest
if [ "$DO_LATEST" = true ]; then
    PG_FILE=$(get_latest "$PG_BACKUP_DIR" "backup_*.dump.gz")
    REDIS_FILE=$(get_latest "$REDIS_BACKUP_DIR" "dump_*.rdb.gz")

    if [ -z "$PG_FILE" ] && [ -z "$REDIS_FILE" ]; then
        error "No backups found"
    fi

    echo ""
    echo "Latest backups found:"
    [ -n "$PG_FILE" ] && echo "  PostgreSQL: $PG_FILE"
    [ -n "$REDIS_FILE" ] && echo "  Redis: $REDIS_FILE"
    echo ""
fi

# Confirm before restore
if [ -n "$PG_FILE" ] || [ -n "$REDIS_FILE" ]; then
    echo -e "${RED}WARNING: This will REPLACE all current data!${NC}"
    echo ""
    [ -n "$PG_FILE" ] && echo "  PostgreSQL: $PG_FILE"
    [ -n "$REDIS_FILE" ] && echo "  Redis: $REDIS_FILE"
    echo ""
    read -p "Are you sure you want to continue? (yes/no): " confirm

    if [ "$confirm" != "yes" ]; then
        echo "Restore cancelled."
        exit 0
    fi

    echo ""

    # Perform restore
    if [ -n "$PG_FILE" ]; then
        restore_postgres "$PG_FILE"
        echo ""
    fi

    if [ -n "$REDIS_FILE" ]; then
        restore_redis "$REDIS_FILE"
        echo ""
    fi

    log "=========================================="
    log "Restore complete!"
    log "=========================================="

    # Verify data
    echo ""
    echo "Verification:"
    docker exec "$PG_CONTAINER" psql -U "$PG_USER" -d "$PG_DB" -c "SELECT COUNT(*) as users FROM users;" 2>/dev/null || true
    docker exec "$PG_CONTAINER" psql -U "$PG_USER" -d "$PG_DB" -c "SELECT COUNT(*) as links FROM links WHERE is_deleted = FALSE;" 2>/dev/null || true
fi
