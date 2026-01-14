package storage

import "context"

// CleanupSoftDeletedLinks permanently deletes links that were soft-deleted
// more than 30 days ago. Returns the number of deleted rows.
func (p *PostgresDB) CleanupSoftDeletedLinks(ctx context.Context) (int64, error) {
	query := `
		DELETE FROM links
		WHERE is_deleted = TRUE
		AND deleted_at < NOW() - INTERVAL '30 days'
	`
	result, err := p.db.ExecContext(ctx, query)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}
