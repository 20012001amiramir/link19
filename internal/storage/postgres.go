package storage

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/lib/pq"
)

// PostgresDB wraps PostgreSQL database connection
type PostgresDB struct {
	db *sql.DB
}

// NewPostgresDB creates a new PostgreSQL connection
func NewPostgresDB(connString string) (*PostgresDB, error) {
	db, err := sql.Open("postgres", connString)
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %w", err)
	}

	// Set connection pool settings
	db.SetMaxOpenConns(25)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(5 * time.Minute)

	// Test connection
	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("failed to ping database: %w", err)
	}

	return &PostgresDB{db: db}, nil
}

// Close closes the database connection
func (p *PostgresDB) Close() error {
	return p.db.Close()
}

// DB returns the underlying sql.DB connection
func (p *PostgresDB) DB() *sql.DB {
	return p.db
}

// User operations

// CreateUser creates a new user
func (p *PostgresDB) CreateUser(user *User) error {
	query := `
		INSERT INTO users (telegram_id, username, subscription_type, subscription_until)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (telegram_id) DO UPDATE
		SET username = EXCLUDED.username
		RETURNING created_at
	`
	return p.db.QueryRow(query, user.TelegramID, user.Username, user.SubscriptionType, user.SubscriptionUntil).Scan(&user.CreatedAt)
}

// GetUser retrieves a user by Telegram ID
func (p *PostgresDB) GetUser(telegramID int64) (*User, error) {
	user := &User{}
	query := `
		SELECT telegram_id, username, subscription_type, subscription_until, created_at,
		       COALESCE(is_blocked, FALSE), COALESCE(block_type, ''), COALESCE(blocked_reason, ''), blocked_at,
		       trial_used_at
		FROM users WHERE telegram_id = $1
	`
	err := p.db.QueryRow(query, telegramID).Scan(
		&user.TelegramID, &user.Username, &user.SubscriptionType,
		&user.SubscriptionUntil, &user.CreatedAt,
		&user.IsBlocked, &user.BlockType, &user.BlockedReason, &user.BlockedAt,
		&user.TrialUsedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return user, nil
}

// UpdateSubscription updates user's subscription
func (p *PostgresDB) UpdateSubscription(telegramID int64, subType string, until time.Time) error {
	query := `
		UPDATE users
		SET subscription_type = $1,
		    subscription_until = $2,
		    trial_used_at = COALESCE(trial_used_at, NOW())
		WHERE telegram_id = $3
	`
	_, err := p.db.Exec(query, subType, until, telegramID)
	return err
}

// GrantTrialSubscription gives 7-day trial to new user
// Returns true if trial was granted, false if already used or has active subscription
func (p *PostgresDB) GrantTrialSubscription(telegramID int64) (bool, error) {
	// Atomic operation: grant trial only if:
	// 1. trial_used_at IS NULL (never used trial)
	// 2. No active subscription (subscription_until is NULL or expired)
	query := `
		UPDATE users
		SET subscription_type = 'trial',
		    subscription_until = NOW() + INTERVAL '7 days',
		    trial_used_at = NOW()
		WHERE telegram_id = $1
		  AND trial_used_at IS NULL
		  AND (subscription_until IS NULL OR subscription_until < NOW())
		RETURNING telegram_id
	`
	var id int64
	err := p.db.QueryRow(query, telegramID).Scan(&id)
	if err == sql.ErrNoRows {
		return false, nil // Trial already used
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// GetExpiredPremiumUsers returns users whose premium expired within last 24h
// and haven't been downgraded yet (subscription_type != 'free')
func (p *PostgresDB) GetExpiredPremiumUsers() ([]*User, error) {
	query := `
		SELECT telegram_id, username, subscription_type, subscription_until, created_at,
		       COALESCE(is_blocked, FALSE), COALESCE(block_type, ''), COALESCE(blocked_reason, ''), blocked_at,
		       trial_used_at
		FROM users
		WHERE subscription_until < NOW()
		  AND subscription_until > NOW() - INTERVAL '24 hours'
		  AND subscription_type NOT IN ('free')
	`
	rows, err := p.db.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var users []*User
	for rows.Next() {
		user := &User{}
		if err := rows.Scan(
			&user.TelegramID, &user.Username, &user.SubscriptionType,
			&user.SubscriptionUntil, &user.CreatedAt,
			&user.IsBlocked, &user.BlockType, &user.BlockedReason, &user.BlockedAt,
			&user.TrialUsedAt,
		); err != nil {
			return nil, err
		}
		users = append(users, user)
	}
	return users, rows.Err()
}

// DegradeExpiredSubscription downgrades user to free tier
// - Sets 48h expiration on all their links without expiration
// - Soft-blocks links beyond free tier limit (keeps first N active)
func (p *PostgresDB) DegradeExpiredSubscription(telegramID int64, freeLinksLimit int) error {
	tx, err := p.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// 1. Update user to free tier
	_, err = tx.Exec(`
		UPDATE users
		SET subscription_type = 'free'
		WHERE telegram_id = $1
		  AND subscription_until < NOW()
		  AND subscription_type != 'free'
	`, telegramID)
	if err != nil {
		return err
	}

	// 2. Set 48h expiration on links without expiration
	_, err = tx.Exec(`
		UPDATE links
		SET expires_at = NOW() + INTERVAL '48 hours'
		WHERE user_id = $1
		  AND expires_at IS NULL
		  AND (is_deleted = FALSE OR is_deleted IS NULL)
	`, telegramID)
	if err != nil {
		return err
	}

	// 3. Soft-block links beyond free limit (keep first N by created_at)
	_, err = tx.Exec(`
		UPDATE links
		SET state = 'blocked',
		    is_blocked = TRUE,
		    blocked_reason = 'Превышен лимит бесплатного тарифа',
		    blocked_at = NOW()
		WHERE user_id = $1
		  AND (is_deleted = FALSE OR is_deleted IS NULL)
		  AND COALESCE(state, 'active') = 'active'
		  AND id NOT IN (
		      SELECT id FROM links
		      WHERE user_id = $1 AND (is_deleted = FALSE OR is_deleted IS NULL)
		      ORDER BY created_at ASC
		      LIMIT $2
		  )
	`, telegramID, freeLinksLimit)
	if err != nil {
		return err
	}

	return tx.Commit()
}

// Link operations

// CreateLink creates a new shortened link
func (p *PostgresDB) CreateLink(link *Link) error {
	query := `
		INSERT INTO links (short_code, long_url, user_id, smart_link_config, expires_at)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, created_at
	`
	return p.db.QueryRow(query, link.ShortCode, link.LongURL, link.UserID, link.SmartLinkConfig, link.ExpiresAt).
		Scan(&link.ID, &link.CreatedAt)
}

// GetLink retrieves a link by short code
func (p *PostgresDB) GetLink(shortCode string) (*Link, error) {
	link := &Link{}
	query := `
		SELECT id, short_code, long_url, user_id, smart_link_config, created_at,
		       expires_at, COALESCE(is_blocked, FALSE), COALESCE(blocked_reason, ''), blocked_at,
		       COALESCE(state, 'active'), COALESCE(risk_score, 0), COALESCE(risk_factors, '[]'::jsonb),
		       COALESCE(quarantine_reason, '')
		FROM links WHERE short_code = $1
	`
	err := p.db.QueryRow(query, shortCode).Scan(
		&link.ID, &link.ShortCode, &link.LongURL, &link.UserID,
		&link.SmartLinkConfig, &link.CreatedAt,
		&link.ExpiresAt, &link.IsBlocked, &link.BlockedReason, &link.BlockedAt,
		&link.State, &link.RiskScore, &link.RiskFactors, &link.QuarantineReason,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return link, nil
}

// GetUserLinks retrieves all links for a user
func (p *PostgresDB) GetUserLinks(telegramID int64, limit, offset int, search ...string) ([]*Link, error) {
	// Validate input lengths to prevent DoS
	searchStr := ""
	if len(search) > 0 {
		searchStr = search[0]
		if len(searchStr) > 200 {
			searchStr = searchStr[:200]
		}
	}

	// Base query
	query := `
		SELECT id, short_code, long_url, user_id, smart_link_config, created_at,
		       expires_at, COALESCE(is_blocked, FALSE), COALESCE(blocked_reason, ''), blocked_at
		FROM links
		WHERE user_id = $1 AND (is_deleted = FALSE OR is_deleted IS NULL)`

	args := []interface{}{telegramID}
	argNum := 2

	// Server-side search with ILIKE (AAA Polish)
	if searchStr != "" {
		searchPattern := "%" + searchStr + "%"
		query += fmt.Sprintf(` AND (short_code ILIKE $%d OR long_url ILIKE $%d)`, argNum, argNum)
		args = append(args, searchPattern)
		argNum++
	}

	query += fmt.Sprintf(` ORDER BY created_at DESC LIMIT $%d OFFSET $%d`, argNum, argNum+1)
	args = append(args, limit, offset)

	rows, err := p.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var links []*Link
	for rows.Next() {
		link := &Link{}
		err := rows.Scan(&link.ID, &link.ShortCode, &link.LongURL, &link.UserID,
			&link.SmartLinkConfig, &link.CreatedAt,
			&link.ExpiresAt, &link.IsBlocked, &link.BlockedReason, &link.BlockedAt)
		if err != nil {
			return nil, err
		}
		links = append(links, link)
	}
	return links, rows.Err()
}

// CountUserLinks counts total links for a user (excluding soft-deleted)
func (p *PostgresDB) CountUserLinks(telegramID int64) (int, error) {
	var count int
	query := `SELECT COUNT(*) FROM links WHERE user_id = $1 AND (is_deleted = FALSE OR is_deleted IS NULL)`
	err := p.db.QueryRow(query, telegramID).Scan(&count)
	return count, err
}

// DeleteLink deletes a link by short code (with owner check)
func (p *PostgresDB) DeleteLink(shortCode string, userID int64) error {
	query := `
		DELETE FROM links
		WHERE short_code = $1 AND user_id = $2
	`
	result, err := p.db.Exec(query, shortCode, userID)
	if err != nil {
		return err
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}

	if rows == 0 {
		return fmt.Errorf("link not found or access denied")
	}

	return nil
}

// SoftDeleteLink marks a link as deleted (with owner check)
func (p *PostgresDB) SoftDeleteLink(shortCode string, userID int64) error {
	query := `
		UPDATE links
		SET is_deleted = TRUE, deleted_at = NOW()
		WHERE short_code = $1 AND user_id = $2 AND (is_deleted = FALSE OR is_deleted IS NULL)
	`
	result, err := p.db.Exec(query, shortCode, userID)
	if err != nil {
		return err
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}

	if rows == 0 {
		return fmt.Errorf("link not found or access denied")
	}

	return nil
}

// RestoreLink restores a soft-deleted link (with owner check)
func (p *PostgresDB) RestoreLink(shortCode string, userID int64) error {
	query := `
		UPDATE links
		SET is_deleted = FALSE, deleted_at = NULL
		WHERE short_code = $1 AND user_id = $2 AND is_deleted = TRUE
	`
	result, err := p.db.Exec(query, shortCode, userID)
	if err != nil {
		return err
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}

	if rows == 0 {
		return fmt.Errorf("link not found or not deleted")
	}

	return nil
}

// CheckLinkOwnership checks if a user owns a link
func (p *PostgresDB) CheckLinkOwnership(shortCode string, userID int64) (bool, error) {
	var exists bool
	query := `SELECT EXISTS(SELECT 1 FROM links WHERE short_code = $1 AND user_id = $2)`
	err := p.db.QueryRow(query, shortCode, userID).Scan(&exists)
	return exists, err
}

// Analytics operations

// IncrementClick increments click counter using PostgreSQL function
func (p *PostgresDB) IncrementClick(linkID, country, platform string, date time.Time) error {
	query := `SELECT increment_click($1, $2, $3, $4)`
	_, err := p.db.Exec(query, linkID, date, country, platform)
	return err
}

// IncrementClickWithReferrer increments click counter with referrer tracking
func (p *PostgresDB) IncrementClickWithReferrer(linkID, country, platform, referrer string, date time.Time) error {
	query := `SELECT increment_click_with_referrer($1, $2, $3, $4, $5)`
	_, err := p.db.Exec(query, linkID, date, country, platform, referrer)
	return err
}

// GetLinkStats retrieves statistics for a link
func (p *PostgresDB) GetLinkStats(shortCode string) (*LinkStats, error) {
	// Get basic link info
	link, err := p.GetLink(shortCode)
	if err != nil || link == nil {
		return nil, err
	}

	stats := &LinkStats{
		ShortCode: link.ShortCode,
		LongURL:   link.LongURL,
		CreatedAt: link.CreatedAt,
	}

	// Get total clicks
	query := `SELECT COALESCE(SUM(count), 0) FROM clicks WHERE link_id = $1`
	err = p.db.QueryRow(query, link.ID).Scan(&stats.TotalClicks)
	if err != nil {
		return nil, err
	}

	// Get clicks by date
	query = `
		SELECT date, SUM(count) as count
		FROM clicks WHERE link_id = $1
		GROUP BY date
		ORDER BY date DESC
		LIMIT 30
	`
	rows, err := p.db.Query(query, link.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var cbd ClickByDate
		if err := rows.Scan(&cbd.Date, &cbd.Count); err != nil {
			return nil, err
		}
		stats.ClicksByDate = append(stats.ClicksByDate, cbd)
	}

	// Get clicks by platform
	query = `
		SELECT platform, SUM(count) as count
		FROM clicks WHERE link_id = $1
		GROUP BY platform
		ORDER BY count DESC
	`
	rows, err = p.db.Query(query, link.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var cbp ClickByPlatform
		if err := rows.Scan(&cbp.Platform, &cbp.Count); err != nil {
			return nil, err
		}
		stats.ClicksByPlatform = append(stats.ClicksByPlatform, cbp)
	}

	return stats, nil
}

// GetUserStats retrieves user's total statistics
func (p *PostgresDB) GetUserStats(telegramID int64) (*UserStats, error) {
	stats := &UserStats{}
	query := `
		SELECT total_links, total_clicks
		FROM user_stats WHERE telegram_id = $1
	`
	err := p.db.QueryRow(query, telegramID).Scan(&stats.TotalLinks, &stats.TotalClicks)
	if err == sql.ErrNoRows {
		return &UserStats{}, nil
	}
	if err != nil {
		return nil, err
	}
	return stats, nil
}

// ReferrerCount represents click count by referrer
type ReferrerCount struct {
	Referrer string
	Count    int
}

// GetClicksByReferrer retrieves click counts grouped by referrer
func (p *PostgresDB) GetClicksByReferrer(shortCode string) ([]ReferrerCount, error) {
	// Get link to get ID
	link, err := p.GetLink(shortCode)
	if err != nil || link == nil {
		return nil, err
	}

	query := `
		SELECT COALESCE(referrer, 'direct') as referrer, SUM(count) as count
		FROM clicks WHERE link_id = $1 AND referrer IS NOT NULL
		GROUP BY referrer
		ORDER BY count DESC
		LIMIT 10
	`
	rows, err := p.db.Query(query, link.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var results []ReferrerCount
	for rows.Next() {
		var rc ReferrerCount
		if err := rows.Scan(&rc.Referrer, &rc.Count); err != nil {
			return nil, err
		}
		results = append(results, rc)
	}
	return results, rows.Err()
}

// CountryCount holds click statistics by country
type CountryCount struct {
	Country string
	Count   int
}

// GetClicksByCountry retrieves click counts grouped by country
func (p *PostgresDB) GetClicksByCountry(shortCode string) ([]CountryCount, error) {
	// Get link to get ID
	link, err := p.GetLink(shortCode)
	if err != nil || link == nil {
		return nil, err
	}

	query := `
		SELECT COALESCE(country, 'Unknown') as country, SUM(count) as count
		FROM clicks WHERE link_id = $1
		GROUP BY country
		ORDER BY count DESC
		LIMIT 10
	`
	rows, err := p.db.Query(query, link.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var results []CountryCount
	for rows.Next() {
		var cc CountryCount
		if err := rows.Scan(&cc.Country, &cc.Count); err != nil {
			return nil, err
		}
		results = append(results, cc)
	}
	return results, rows.Err()
}

// Payment operations

// CreatePayment creates a new payment record
func (p *PostgresDB) CreatePayment(payment *Payment) error {
	query := `
		INSERT INTO payments (user_id, amount, currency, status, provider, provider_payment_id)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id, created_at, updated_at
	`
	return p.db.QueryRow(query, payment.UserID, payment.Amount, payment.Currency, payment.Status, payment.Provider, payment.ProviderPaymentID).
		Scan(&payment.ID, &payment.CreatedAt, &payment.UpdatedAt)
}

// UpdatePaymentStatus updates payment status
func (p *PostgresDB) UpdatePaymentStatus(paymentID, status string) error {
	query := `UPDATE payments SET status = $1 WHERE id = $2`
	_, err := p.db.Exec(query, status, paymentID)
	return err
}

// GetAllPayments returns all payments with optional filtering
func (p *PostgresDB) GetAllPayments(limit, offset int) ([]Payment, int, error) {
	// Get total count
	var total int
	countQuery := `SELECT COUNT(*) FROM payments`
	if err := p.db.QueryRow(countQuery).Scan(&total); err != nil {
		return nil, 0, err
	}

	// Get payments with pagination
	query := `
		SELECT id, user_id, amount, currency, status, provider,
		       COALESCE(provider_payment_id, ''), created_at, updated_at
		FROM payments
		ORDER BY created_at DESC
		LIMIT $1 OFFSET $2
	`
	rows, err := p.db.Query(query, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var payments []Payment
	for rows.Next() {
		var payment Payment
		err := rows.Scan(
			&payment.ID,
			&payment.UserID,
			&payment.Amount,
			&payment.Currency,
			&payment.Status,
			&payment.Provider,
			&payment.ProviderPaymentID,
			&payment.CreatedAt,
			&payment.UpdatedAt,
		)
		if err != nil {
			return nil, 0, err
		}
		payments = append(payments, payment)
	}

	return payments, total, nil
}

// ========================================
// Admin operations
// ========================================

// LinkFilters for filtering links in admin panel
type LinkFilters struct {
	Search    string
	Status    string // "active", "blocked", "expired", "expiring_soon"
	UserID    int64
	SortBy    string
	SortOrder string
}

// UserFilters for filtering users in admin panel
type UserFilters struct {
	Search    string
	Status    string // "active", "blocked"
	Plan      string // "free", "premium"
	SortBy    string
	SortOrder string
}

// AdminLinkResult includes link with user info for admin display
type AdminLinkResult struct {
	Link     *Link
	Username string
}

// AdminUserResult includes user with link count for admin display
type AdminUserResult struct {
	User      *User
	LinkCount int
}

// GetAllLinks retrieves all links with pagination and filters for admin
func (p *PostgresDB) GetAllLinks(limit, offset int, filters LinkFilters) ([]*AdminLinkResult, int, error) {
	// Validate input lengths to prevent DoS
	if len(filters.Search) > 200 {
		filters.Search = filters.Search[:200]
	}

	// Build WHERE clause
	where := "1=1"
	args := []interface{}{}
	argNum := 1

	if filters.Search != "" {
		where += fmt.Sprintf(" AND (l.short_code ILIKE $%d OR l.long_url ILIKE $%d)", argNum, argNum)
		args = append(args, "%"+filters.Search+"%")
		argNum++
	}

	if filters.UserID > 0 {
		where += fmt.Sprintf(" AND l.user_id = $%d", argNum)
		args = append(args, filters.UserID)
		argNum++
	}

	switch filters.Status {
	case "blocked":
		where += " AND (COALESCE(l.is_blocked, FALSE) = TRUE OR COALESCE(l.state, 'active') = 'blocked')"
		where += " AND COALESCE(l.is_deleted, FALSE) = FALSE" // exclude deleted
	case "quarantined":
		where += " AND COALESCE(l.state, 'active') = 'quarantined'"
		where += " AND COALESCE(l.is_deleted, FALSE) = FALSE" // exclude deleted
	case "expired":
		where += " AND (COALESCE(l.state, 'active') = 'expired' OR (l.expires_at IS NOT NULL AND l.expires_at < NOW()))"
		where += " AND COALESCE(l.is_deleted, FALSE) = FALSE" // exclude deleted
	case "expiring_soon":
		where += " AND l.expires_at IS NOT NULL AND l.expires_at > NOW() AND l.expires_at < NOW() + INTERVAL '6 hours'"
		where += " AND COALESCE(l.is_deleted, FALSE) = FALSE" // exclude deleted
	case "active":
		where += " AND COALESCE(l.is_blocked, FALSE) = FALSE AND COALESCE(l.state, 'active') IN ('active', '') AND (l.expires_at IS NULL OR l.expires_at > NOW())"
		where += " AND COALESCE(l.is_deleted, FALSE) = FALSE" // exclude deleted
	case "risky":
		where += " AND COALESCE(l.risk_score, 0) >= 50"
		where += " AND COALESCE(l.is_deleted, FALSE) = FALSE" // exclude deleted
	case "smart":
		where += " AND l.smart_link_config IS NOT NULL"
		where += " AND COALESCE(l.is_deleted, FALSE) = FALSE" // exclude deleted
	case "deleted":
		where += " AND COALESCE(l.is_deleted, FALSE) = TRUE" // show only deleted
	default:
		// By default, exclude deleted links
		where += " AND COALESCE(l.is_deleted, FALSE) = FALSE"
	}

	// Get total count
	countQuery := fmt.Sprintf("SELECT COUNT(*) FROM links l WHERE %s", where)
	var total int
	err := p.db.QueryRow(countQuery, args...).Scan(&total)
	if err != nil {
		return nil, 0, err
	}

	// Build ORDER BY
	orderBy := "l.created_at DESC"
	if filters.SortBy != "" {
		order := "DESC"
		if filters.SortOrder == "asc" {
			order = "ASC"
		}
		switch filters.SortBy {
		case "created_at":
			orderBy = fmt.Sprintf("l.created_at %s", order)
		case "expires_at":
			orderBy = fmt.Sprintf("l.expires_at %s NULLS LAST", order)
		case "short_code":
			orderBy = fmt.Sprintf("l.short_code %s", order)
		}
	}

	// Get links with user info
	query := fmt.Sprintf(`
		SELECT l.id, l.short_code, l.long_url, l.user_id, l.smart_link_config, l.created_at,
		       l.expires_at, COALESCE(l.is_blocked, FALSE), COALESCE(l.blocked_reason, ''), l.blocked_at,
		       COALESCE(l.state, 'active'), COALESCE(l.risk_score, 0), l.risk_factors,
		       COALESCE(l.quarantine_reason, ''),
		       COALESCE(l.is_deleted, FALSE), l.deleted_at,
		       COALESCE(u.username, '')
		FROM links l
		LEFT JOIN users u ON l.user_id = u.telegram_id
		WHERE %s
		ORDER BY %s
		LIMIT $%d OFFSET $%d
	`, where, orderBy, argNum, argNum+1)
	args = append(args, limit, offset)

	rows, err := p.db.Query(query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var results []*AdminLinkResult
	for rows.Next() {
		link := &Link{}
		var username string
		err := rows.Scan(&link.ID, &link.ShortCode, &link.LongURL, &link.UserID,
			&link.SmartLinkConfig, &link.CreatedAt,
			&link.ExpiresAt, &link.IsBlocked, &link.BlockedReason, &link.BlockedAt,
			&link.State, &link.RiskScore, &link.RiskFactors, &link.QuarantineReason,
			&link.IsDeleted, &link.DeletedAt,
			&username)
		if err != nil {
			return nil, 0, err
		}
		results = append(results, &AdminLinkResult{Link: link, Username: username})
	}
	return results, total, rows.Err()
}

// GetAllUsers retrieves all users with pagination and filters for admin
func (p *PostgresDB) GetAllUsers(limit, offset int, filters UserFilters) ([]*AdminUserResult, int, error) {
	// Validate input lengths to prevent DoS
	if len(filters.Search) > 200 {
		filters.Search = filters.Search[:200]
	}

	// Build WHERE clause
	where := "1=1"
	args := []interface{}{}
	argNum := 1

	if filters.Search != "" {
		where += fmt.Sprintf(" AND (u.username ILIKE $%d OR CAST(u.telegram_id AS TEXT) ILIKE $%d)", argNum, argNum)
		args = append(args, "%"+filters.Search+"%")
		argNum++
	}

	switch filters.Status {
	case "blocked":
		where += " AND COALESCE(u.is_blocked, FALSE) = TRUE"
	case "active":
		where += " AND COALESCE(u.is_blocked, FALSE) = FALSE"
	}

	switch filters.Plan {
	case "free":
		where += " AND (u.subscription_type = 'free' OR u.subscription_until IS NULL OR u.subscription_until < NOW())"
	case "premium":
		where += " AND u.subscription_type != 'free' AND u.subscription_until > NOW()"
	}

	// Get total count
	countQuery := fmt.Sprintf("SELECT COUNT(*) FROM users u WHERE %s", where)
	var total int
	err := p.db.QueryRow(countQuery, args...).Scan(&total)
	if err != nil {
		return nil, 0, err
	}

	// Build ORDER BY
	orderBy := "u.created_at DESC"
	if filters.SortBy != "" {
		order := "DESC"
		if filters.SortOrder == "asc" {
			order = "ASC"
		}
		switch filters.SortBy {
		case "created_at":
			orderBy = fmt.Sprintf("u.created_at %s", order)
		case "telegram_id":
			orderBy = fmt.Sprintf("u.telegram_id %s", order)
		case "links":
			orderBy = fmt.Sprintf("link_count %s", order)
		}
	}

	// Get users with link count (excluding soft-deleted links)
	query := fmt.Sprintf(`
		SELECT u.telegram_id, u.username, u.subscription_type, u.subscription_until, u.created_at,
		       COALESCE(u.is_blocked, FALSE), COALESCE(u.block_type, ''), COALESCE(u.blocked_reason, ''), u.blocked_at,
		       COUNT(l.id) FILTER (WHERE COALESCE(l.is_deleted, FALSE) = FALSE) as link_count
		FROM users u
		LEFT JOIN links l ON u.telegram_id = l.user_id
		WHERE %s
		GROUP BY u.telegram_id, u.username, u.subscription_type, u.subscription_until, u.created_at,
		         u.is_blocked, u.block_type, u.blocked_reason, u.blocked_at
		ORDER BY %s
		LIMIT $%d OFFSET $%d
	`, where, orderBy, argNum, argNum+1)
	args = append(args, limit, offset)

	rows, err := p.db.Query(query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var results []*AdminUserResult
	for rows.Next() {
		user := &User{}
		var linkCount int
		err := rows.Scan(&user.TelegramID, &user.Username, &user.SubscriptionType,
			&user.SubscriptionUntil, &user.CreatedAt,
			&user.IsBlocked, &user.BlockType, &user.BlockedReason, &user.BlockedAt,
			&linkCount)
		if err != nil {
			return nil, 0, err
		}
		results = append(results, &AdminUserResult{User: user, LinkCount: linkCount})
	}
	return results, total, rows.Err()
}

// UpdateLinkURL updates a link's destination URL
func (p *PostgresDB) UpdateLinkURL(shortCode, newURL string) error {
	query := `UPDATE links SET long_url = $1 WHERE short_code = $2`
	result, err := p.db.Exec(query, newURL, shortCode)
	if err != nil {
		return err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("link not found")
	}
	return nil
}

// UpdateLinkSmartConfig updates a link's smart link configuration
func (p *PostgresDB) UpdateLinkSmartConfig(shortCode string, config *SmartLinkConfig) error {
	query := `UPDATE links SET smart_link_config = $1 WHERE short_code = $2`
	result, err := p.db.Exec(query, config, shortCode)
	if err != nil {
		return err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("link not found")
	}
	return nil
}

// UpdateLink updates a link's URL and SmartLinkConfig (used by LinkService)
func (p *PostgresDB) UpdateLink(link *Link) error {
	query := `UPDATE links SET long_url = $1, smart_link_config = $2 WHERE short_code = $3`
	result, err := p.db.Exec(query, link.LongURL, link.SmartLinkConfig, link.ShortCode)
	if err != nil {
		return err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("link not found")
	}
	return nil
}

// GetLinkIncludingDeleted gets a link by short code including soft-deleted links
func (p *PostgresDB) GetLinkIncludingDeleted(shortCode string) (*Link, error) {
	var link Link
	query := `
		SELECT id, short_code, long_url, user_id, smart_link_config, created_at,
		       expires_at, is_blocked, blocked_reason, blocked_at,
		       COALESCE(state, 'active') as state, COALESCE(risk_score, 0) as risk_score,
		       quarantine_reason, COALESCE(is_deleted, FALSE) as is_deleted, deleted_at
		FROM links
		WHERE short_code = $1
	`
	err := p.db.QueryRow(query, shortCode).Scan(
		&link.ID, &link.ShortCode, &link.LongURL, &link.UserID,
		&link.SmartLinkConfig, &link.CreatedAt,
		&link.ExpiresAt, &link.IsBlocked, &link.BlockedReason, &link.BlockedAt,
		&link.State, &link.RiskScore, &link.QuarantineReason,
		&link.IsDeleted, &link.DeletedAt,
	)
	if err != nil {
		return nil, err
	}
	return &link, nil
}

// SoftDeleteLinkByCode marks a link as deleted without owner check (used by LinkService)
func (p *PostgresDB) SoftDeleteLinkByCode(shortCode string) error {
	query := `
		UPDATE links
		SET is_deleted = TRUE, deleted_at = NOW()
		WHERE short_code = $1 AND (is_deleted = FALSE OR is_deleted IS NULL)
	`
	result, err := p.db.Exec(query, shortCode)
	if err != nil {
		return err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("link not found or already deleted")
	}
	return nil
}

// RestoreLinkByCode restores a soft-deleted link without owner check (used by LinkService)
func (p *PostgresDB) RestoreLinkByCode(shortCode string) error {
	query := `
		UPDATE links
		SET is_deleted = FALSE, deleted_at = NULL
		WHERE short_code = $1 AND is_deleted = TRUE
	`
	result, err := p.db.Exec(query, shortCode)
	if err != nil {
		return err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("link not found or not deleted")
	}
	return nil
}

// BlockLink blocks a link with reason
func (p *PostgresDB) BlockLink(shortCode, reason string) error {
	query := `
		UPDATE links
		SET is_blocked = TRUE, blocked_reason = $1, blocked_at = NOW()
		WHERE short_code = $2
	`
	result, err := p.db.Exec(query, reason, shortCode)
	if err != nil {
		return err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("link not found")
	}
	return nil
}

// UnblockLink unblocks a link
func (p *PostgresDB) UnblockLink(shortCode string) error {
	query := `
		UPDATE links
		SET is_blocked = FALSE, blocked_reason = NULL, blocked_at = NULL
		WHERE short_code = $1
	`
	result, err := p.db.Exec(query, shortCode)
	if err != nil {
		return err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("link not found")
	}
	return nil
}

// ExtendLinkExpiry extends link expiration by given hours
func (p *PostgresDB) ExtendLinkExpiry(shortCode string, hours int) error {
	query := `
		UPDATE links
		SET expires_at = COALESCE(expires_at, NOW()) + $1 * INTERVAL '1 hour'
		WHERE short_code = $2
	`
	result, err := p.db.Exec(query, hours, shortCode)
	if err != nil {
		return err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("link not found")
	}
	return nil
}

// AdminDeleteLink permanently deletes a link without owner check (admin only)
func (p *PostgresDB) AdminDeleteLink(shortCode string) error {
	query := `DELETE FROM links WHERE short_code = $1`
	result, err := p.db.Exec(query, shortCode)
	if err != nil {
		return err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("link not found")
	}
	return nil
}

// AdminSoftDeleteLink soft-deletes a link without owner check (admin only)
func (p *PostgresDB) AdminSoftDeleteLink(shortCode string) error {
	query := `
		UPDATE links
		SET is_deleted = TRUE, deleted_at = NOW()
		WHERE short_code = $1
	`
	result, err := p.db.Exec(query, shortCode)
	if err != nil {
		return err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("link not found")
	}
	return nil
}

// AdminRestoreLink restores a soft-deleted link without owner check (admin only)
func (p *PostgresDB) AdminRestoreLink(shortCode string) error {
	query := `
		UPDATE links
		SET is_deleted = FALSE, deleted_at = NULL
		WHERE short_code = $1 AND is_deleted = TRUE
	`
	result, err := p.db.Exec(query, shortCode)
	if err != nil {
		return err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("link not found or not deleted")
	}
	return nil
}

// BlockUser blocks a user with type and reason
func (p *PostgresDB) BlockUser(telegramID int64, blockType, reason string) error {
	query := `
		UPDATE users
		SET is_blocked = TRUE, block_type = $1, blocked_reason = $2, blocked_at = NOW()
		WHERE telegram_id = $3
	`
	result, err := p.db.Exec(query, blockType, reason, telegramID)
	if err != nil {
		return err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("user not found")
	}
	return nil
}

// UnblockUser unblocks a user
func (p *PostgresDB) UnblockUser(telegramID int64) error {
	query := `
		UPDATE users
		SET is_blocked = FALSE, block_type = NULL, blocked_reason = NULL, blocked_at = NULL
		WHERE telegram_id = $1
	`
	result, err := p.db.Exec(query, telegramID)
	if err != nil {
		return err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("user not found")
	}
	return nil
}

// GrantPremium grants premium subscription to user
func (p *PostgresDB) GrantPremium(telegramID int64, days int, subType string) error {
	until := time.Now().AddDate(0, 0, days)
	query := `
		UPDATE users
		SET subscription_type = $1,
		    subscription_until = $2,
		    trial_used_at = COALESCE(trial_used_at, NOW())
		WHERE telegram_id = $3
	`
	result, err := p.db.Exec(query, subType, until, telegramID)
	if err != nil {
		return err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("user not found")
	}

	// Clear expires_at on all user's links (premium users don't have expiration)
	_, err = p.db.Exec(`UPDATE links SET expires_at = NULL WHERE user_id = $1`, telegramID)
	return err
}

// GrantLifetimePremium grants lifetime premium subscription to user
func (p *PostgresDB) GrantLifetimePremium(telegramID int64) error {
	// Set subscription_until to year 2099 (effectively forever)
	until := time.Date(2099, 12, 31, 23, 59, 59, 0, time.UTC)
	query := `
		UPDATE users
		SET subscription_type = 'lifetime',
		    subscription_until = $1,
		    trial_used_at = COALESCE(trial_used_at, NOW())
		WHERE telegram_id = $2
	`
	result, err := p.db.Exec(query, until, telegramID)
	if err != nil {
		return err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("user not found")
	}

	// Clear expires_at on all user's links (premium users don't have expiration)
	_, err = p.db.Exec(`UPDATE links SET expires_at = NULL WHERE user_id = $1`, telegramID)
	return err
}

// RevokePremium revokes premium and sets expiration on links
func (p *PostgresDB) RevokePremium(telegramID int64) error {
	query := `
		UPDATE users
		SET subscription_type = 'free', subscription_until = NULL
		WHERE telegram_id = $1
	`
	result, err := p.db.Exec(query, telegramID)
	if err != nil {
		return err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("user not found")
	}

	// Set expires_at on all user's links (48h from now)
	_, err = p.db.Exec(`UPDATE links SET expires_at = NOW() + INTERVAL '48 hours' WHERE user_id = $1`, telegramID)
	return err
}

// BulkDeleteLinks deletes multiple links
func (p *PostgresDB) BulkDeleteLinks(shortCodes []string) (int, error) {
	if len(shortCodes) == 0 {
		return 0, nil
	}
	query := `DELETE FROM links WHERE short_code = ANY($1)`
	result, err := p.db.Exec(query, pq.Array(shortCodes))
	if err != nil {
		return 0, err
	}
	rows, _ := result.RowsAffected()
	return int(rows), nil
}

// BulkBlockLinks blocks multiple links
func (p *PostgresDB) BulkBlockLinks(shortCodes []string, reason string) (int, error) {
	if len(shortCodes) == 0 {
		return 0, nil
	}
	query := `
		UPDATE links
		SET is_blocked = TRUE, blocked_reason = $1, blocked_at = NOW()
		WHERE short_code = ANY($2)
	`
	result, err := p.db.Exec(query, reason, pq.Array(shortCodes))
	if err != nil {
		return 0, err
	}
	rows, _ := result.RowsAffected()
	return int(rows), nil
}

// BulkUnblockLinks unblocks multiple links
func (p *PostgresDB) BulkUnblockLinks(shortCodes []string) (int, error) {
	if len(shortCodes) == 0 {
		return 0, nil
	}
	query := `
		UPDATE links
		SET is_blocked = FALSE, blocked_reason = NULL, blocked_at = NULL
		WHERE short_code = ANY($1)
	`
	result, err := p.db.Exec(query, pq.Array(shortCodes))
	if err != nil {
		return 0, err
	}
	rows, _ := result.RowsAffected()
	return int(rows), nil
}

// BulkExtendLinks extends expiration for multiple links
func (p *PostgresDB) BulkExtendLinks(shortCodes []string, hours int) (int, error) {
	if len(shortCodes) == 0 {
		return 0, nil
	}
	query := `
		UPDATE links
		SET expires_at = COALESCE(expires_at, NOW()) + $1 * INTERVAL '1 hour'
		WHERE short_code = ANY($2)
	`
	result, err := p.db.Exec(query, hours, pq.Array(shortCodes))
	if err != nil {
		return 0, err
	}
	rows, _ := result.RowsAffected()
	return int(rows), nil
}

// GetLinkByID retrieves link by ID
func (p *PostgresDB) GetLinkByID(id string) (*Link, error) {
	link := &Link{}
	query := `
		SELECT id, short_code, long_url, user_id, smart_link_config, created_at,
		       expires_at, COALESCE(is_blocked, FALSE), COALESCE(blocked_reason, ''), blocked_at
		FROM links WHERE id = $1
	`
	err := p.db.QueryRow(query, id).Scan(
		&link.ID, &link.ShortCode, &link.LongURL, &link.UserID,
		&link.SmartLinkConfig, &link.CreatedAt,
		&link.ExpiresAt, &link.IsBlocked, &link.BlockedReason, &link.BlockedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return link, nil
}

// ========================================
// Abuse Reports
// ========================================

// AbuseStats contains abuse statistics for dashboard
type AbuseStats struct {
	LinksCreated24h int     `json:"links_created_24h"`
	LinksBlocked24h int     `json:"links_blocked_24h"`
	BlockRate       float64 `json:"block_rate"`
	ReportsTotal    int     `json:"reports_total"`
	ReportsPending  int     `json:"reports_pending"`
}

// AbuseReport represents an abuse report
type AbuseReport struct {
	ID             string     `json:"id"`
	ShortCode      string     `json:"short_code"`
	Reason         string     `json:"reason"`
	Description    string     `json:"description"`
	ReporterEmail  string     `json:"reporter_email,omitempty"`
	ReporterIPHash string     `json:"-"` // Don't expose IP hash
	Status         string     `json:"status"`
	ResolutionNote string     `json:"resolution_note,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	ProcessedAt    *time.Time `json:"processed_at,omitempty"`
}

// GetAbuseStats returns abuse statistics for the last 24 hours
func (p *PostgresDB) GetAbuseStats() (*AbuseStats, error) {
	stats := &AbuseStats{}

	// Links created in last 24h
	err := p.db.QueryRow(`
		SELECT COUNT(*) FROM links
		WHERE created_at > NOW() - INTERVAL '24 hours'
	`).Scan(&stats.LinksCreated24h)
	if err != nil {
		return nil, fmt.Errorf("failed to get links created: %w", err)
	}

	// Links blocked in last 24h
	err = p.db.QueryRow(`
		SELECT COUNT(*) FROM links
		WHERE is_blocked = true
		AND blocked_at > NOW() - INTERVAL '24 hours'
	`).Scan(&stats.LinksBlocked24h)
	if err != nil {
		return nil, fmt.Errorf("failed to get links blocked: %w", err)
	}

	// Calculate block rate
	if stats.LinksCreated24h > 0 {
		stats.BlockRate = float64(stats.LinksBlocked24h) / float64(stats.LinksCreated24h) * 100
	}

	// Reports stats - check if table exists first
	var tableExists bool
	err = p.db.QueryRow(`
		SELECT EXISTS (
			SELECT FROM information_schema.tables
			WHERE table_name = 'abuse_reports'
		)
	`).Scan(&tableExists)
	if err != nil {
		return nil, fmt.Errorf("failed to check table existence: %w", err)
	}

	if tableExists {
		err = p.db.QueryRow(`
			SELECT
				COUNT(*) FILTER (WHERE status = 'pending'),
				COUNT(*)
			FROM abuse_reports
		`).Scan(&stats.ReportsPending, &stats.ReportsTotal)
		if err != nil {
			return nil, fmt.Errorf("failed to get reports stats: %w", err)
		}
	}

	return stats, nil
}

// GetAbuseReports returns paginated abuse reports
func (p *PostgresDB) GetAbuseReports(limit, offset int, status string) ([]AbuseReport, int, error) {
	// Check if table exists
	var tableExists bool
	err := p.db.QueryRow(`
		SELECT EXISTS (
			SELECT FROM information_schema.tables
			WHERE table_name = 'abuse_reports'
		)
	`).Scan(&tableExists)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to check table existence: %w", err)
	}

	if !tableExists {
		return []AbuseReport{}, 0, nil
	}

	// Get total count
	var total int
	countQuery := `SELECT COUNT(*) FROM abuse_reports WHERE status = $1`
	if status == "all" {
		countQuery = `SELECT COUNT(*) FROM abuse_reports`
		err = p.db.QueryRow(countQuery).Scan(&total)
	} else {
		err = p.db.QueryRow(countQuery, status).Scan(&total)
	}
	if err != nil {
		return nil, 0, fmt.Errorf("failed to count reports: %w", err)
	}

	// Get reports
	var rows *sql.Rows
	query := `
		SELECT id, short_code, reason, COALESCE(description, ''), COALESCE(reporter_email, ''),
		       status, COALESCE(resolution_note, ''), created_at, processed_at
		FROM abuse_reports
		WHERE status = $1
		ORDER BY created_at DESC
		LIMIT $2 OFFSET $3
	`
	if status == "all" {
		query = `
			SELECT id, short_code, reason, COALESCE(description, ''), COALESCE(reporter_email, ''),
			       status, COALESCE(resolution_note, ''), created_at, processed_at
			FROM abuse_reports
			ORDER BY created_at DESC
			LIMIT $1 OFFSET $2
		`
		rows, err = p.db.Query(query, limit, offset)
	} else {
		rows, err = p.db.Query(query, status, limit, offset)
	}
	if err != nil {
		return nil, 0, fmt.Errorf("failed to query reports: %w", err)
	}
	defer rows.Close()

	var reports []AbuseReport
	for rows.Next() {
		var r AbuseReport
		err := rows.Scan(
			&r.ID, &r.ShortCode, &r.Reason, &r.Description, &r.ReporterEmail,
			&r.Status, &r.ResolutionNote, &r.CreatedAt, &r.ProcessedAt,
		)
		if err != nil {
			return nil, 0, fmt.Errorf("failed to scan report: %w", err)
		}
		reports = append(reports, r)
	}

	return reports, total, nil
}

// ResolveReport marks an abuse report as resolved
func (p *PostgresDB) ResolveReport(id, status, note string) error {
	// Check if table exists
	var tableExists bool
	err := p.db.QueryRow(`
		SELECT EXISTS (
			SELECT FROM information_schema.tables
			WHERE table_name = 'abuse_reports'
		)
	`).Scan(&tableExists)
	if err != nil {
		return fmt.Errorf("failed to check table existence: %w", err)
	}

	if !tableExists {
		return fmt.Errorf("abuse_reports table does not exist")
	}

	query := `
		UPDATE abuse_reports
		SET status = $1, resolution_note = $2, processed_at = NOW()
		WHERE id = $3
	`
	result, err := p.db.Exec(query, status, note, id)
	if err != nil {
		return fmt.Errorf("failed to resolve report: %w", err)
	}

	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("report not found")
	}

	return nil
}

// GetShortCodeByReportID returns the short code for a given report ID
func (p *PostgresDB) GetShortCodeByReportID(reportID string) (string, error) {
	var shortCode string
	err := p.db.QueryRow(`SELECT short_code FROM abuse_reports WHERE id = $1`, reportID).Scan(&shortCode)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return shortCode, nil
}

// ========================================
// Events operations (AAA WebApp)
// ========================================

// CreateEvent creates a new user event with deduplication
func (p *PostgresDB) CreateEvent(userID int64, linkID *string, eventType string, severity int, title string, data map[string]interface{}, dedupeKey *string) error {
	// Handle data JSON - use nil for SQL NULL when data is empty
	var dataJSON interface{}
	if data != nil && len(data) > 0 {
		jsonBytes, err := json.Marshal(data)
		if err != nil {
			return fmt.Errorf("failed to marshal event data: %w", err)
		}
		dataJSON = jsonBytes
	}

	query := `
		INSERT INTO user_events (user_id, link_id, event_type, severity, title, data, dedupe_key)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (user_id, dedupe_key) WHERE dedupe_key IS NOT NULL DO NOTHING
	`
	_, err := p.db.Exec(query, userID, linkID, eventType, severity, title, dataJSON, dedupeKey)
	return err
}

// GetUserEvents retrieves user events with cursor pagination
// cursor format: "created_at_id" (e.g., "2026-01-12T10:00:00Z_123")
func (p *PostgresDB) GetUserEvents(userID int64, limit int, cursor string) ([]*UserEvent, string, int, error) {
	// Get last_events_read_at for is_read computation
	var lastReadAt *time.Time
	err := p.db.QueryRow(`SELECT last_events_read_at FROM users WHERE telegram_id = $1`, userID).Scan(&lastReadAt)
	if err != nil && err != sql.ErrNoRows {
		return nil, "", 0, err
	}

	// Parse cursor if provided
	var cursorTime time.Time
	var cursorID int64
	if cursor != "" {
		// Parse "2006-01-02T15:04:05Z07:00_123" format
		parts := splitCursor(cursor)
		if len(parts) == 2 {
			cursorTime, _ = time.Parse(time.RFC3339, parts[0])
			cursorID, _ = parseID(parts[1])
		}
	}

	// Build query
	var rows *sql.Rows
	if cursor == "" {
		query := `
			SELECT e.id, e.user_id, e.link_id, e.event_type, e.severity, e.title, e.data, e.created_at,
			       COALESCE(l.short_code, '')
			FROM user_events e
			LEFT JOIN links l ON e.link_id = l.id
			WHERE e.user_id = $1
			ORDER BY e.created_at DESC, e.id DESC
			LIMIT $2
		`
		rows, err = p.db.Query(query, userID, limit+1) // +1 to check if there's more
	} else {
		query := `
			SELECT e.id, e.user_id, e.link_id, e.event_type, e.severity, e.title, e.data, e.created_at,
			       COALESCE(l.short_code, '')
			FROM user_events e
			LEFT JOIN links l ON e.link_id = l.id
			WHERE e.user_id = $1 AND (e.created_at, e.id) < ($2, $3)
			ORDER BY e.created_at DESC, e.id DESC
			LIMIT $4
		`
		rows, err = p.db.Query(query, userID, cursorTime, cursorID, limit+1)
	}
	if err != nil {
		return nil, "", 0, err
	}
	defer rows.Close()

	var events []*UserEvent
	for rows.Next() {
		e := &UserEvent{}
		var dataJSON []byte
		err := rows.Scan(&e.ID, &e.UserID, &e.LinkID, &e.EventType, &e.Severity, &e.Title, &dataJSON, &e.CreatedAt, &e.ShortCode)
		if err != nil {
			return nil, "", 0, err
		}
		if dataJSON != nil {
			json.Unmarshal(dataJSON, &e.Data)
		}
		// Compute is_read
		if lastReadAt != nil {
			e.IsRead = e.CreatedAt.Before(*lastReadAt) || e.CreatedAt.Equal(*lastReadAt)
		}
		events = append(events, e)
	}

	// Check for more and build next cursor
	var nextCursor string
	if len(events) > limit {
		events = events[:limit]
		lastEvent := events[len(events)-1]
		nextCursor = fmt.Sprintf("%s_%d", lastEvent.CreatedAt.Format(time.RFC3339), lastEvent.ID)
	}

	// Get unread count
	var unreadCount int
	if lastReadAt != nil {
		err = p.db.QueryRow(`SELECT COUNT(*) FROM user_events WHERE user_id = $1 AND created_at > $2`, userID, lastReadAt).Scan(&unreadCount)
	} else {
		err = p.db.QueryRow(`SELECT COUNT(*) FROM user_events WHERE user_id = $1`, userID).Scan(&unreadCount)
	}
	if err != nil {
		unreadCount = 0
	}

	return events, nextCursor, unreadCount, nil
}

// MarkEventsRead updates user's last_events_read_at
func (p *PostgresDB) MarkEventsRead(userID int64) error {
	query := `UPDATE users SET last_events_read_at = NOW() WHERE telegram_id = $1`
	_, err := p.db.Exec(query, userID)
	return err
}

// GetUnreadEventCount returns count of unread events
func (p *PostgresDB) GetUnreadEventCount(userID int64) (int, error) {
	var lastReadAt *time.Time
	err := p.db.QueryRow(`SELECT last_events_read_at FROM users WHERE telegram_id = $1`, userID).Scan(&lastReadAt)
	if err != nil && err != sql.ErrNoRows {
		return 0, err
	}

	var count int
	if lastReadAt != nil {
		err = p.db.QueryRow(`SELECT COUNT(*) FROM user_events WHERE user_id = $1 AND created_at > $2`, userID, lastReadAt).Scan(&count)
	} else {
		err = p.db.QueryRow(`SELECT COUNT(*) FROM user_events WHERE user_id = $1`, userID).Scan(&count)
	}
	return count, err
}

// NotifyExpiringLinks creates events for links expiring within 24 hours
func (p *PostgresDB) NotifyExpiringLinks() (int, error) {
	// Find links expiring in the next 24 hours that haven't been notified yet
	query := `
		SELECT l.id, l.short_code, l.user_id, l.expires_at
		FROM links l
		WHERE l.expires_at IS NOT NULL
		  AND l.expires_at > NOW()
		  AND l.expires_at <= NOW() + INTERVAL '24 hours'
		  AND COALESCE(l.is_deleted, FALSE) = FALSE
		  AND l.user_id > 0
		  AND NOT EXISTS (
			SELECT 1 FROM user_events e
			WHERE e.link_id = l.id
			  AND e.event_type = 'expiring'
			  AND e.created_at > NOW() - INTERVAL '24 hours'
		  )
	`
	rows, err := p.db.Query(query)
	if err != nil {
		return 0, err
	}
	defer rows.Close()

	count := 0
	for rows.Next() {
		var linkID string
		var shortCode string
		var userID int64
		var expiresAt time.Time
		if err := rows.Scan(&linkID, &shortCode, &userID, &expiresAt); err != nil {
			continue
		}

		// Calculate hours until expiration
		hoursLeft := int(time.Until(expiresAt).Hours())
		if hoursLeft < 0 {
			hoursLeft = 0
		}

		// Create expiring event
		dedupeKey := fmt.Sprintf("expiring:%s:%s", shortCode, time.Now().Format("20060102"))
		_ = p.CreateEvent(
			userID,
			&linkID,
			EventTypeExpiring,
			EventSeverityWarning,
			fmt.Sprintf("Ссылка %s истекает через %d ч.", shortCode, hoursLeft),
			map[string]interface{}{
				"expires_at": expiresAt,
				"hours_left": hoursLeft,
			},
			&dedupeKey,
		)
		count++
	}

	return count, nil
}

// GetExpiringSubscriptions returns users whose subscription expires within given days
// Returns users who haven't been notified yet (no payment in last 7 days with same subscription type)
func (p *PostgresDB) GetExpiringSubscriptions(withinDays int) ([]User, error) {
	query := `
		SELECT u.telegram_id, u.username, u.subscription_type, u.subscription_until
		FROM users u
		WHERE u.subscription_type != 'free'
		  AND u.subscription_until IS NOT NULL
		  AND u.subscription_until > NOW()
		  AND u.subscription_until <= NOW() + INTERVAL '1 day' * $1
		  AND NOT EXISTS (
			SELECT 1 FROM payments p
			WHERE p.user_id = u.telegram_id
			  AND p.status = 'completed'
			  AND p.created_at > NOW() - INTERVAL '7 days'
		  )
	`
	rows, err := p.db.Query(query, withinDays)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var users []User
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.TelegramID, &u.Username, &u.SubscriptionType, &u.SubscriptionUntil); err != nil {
			continue
		}
		users = append(users, u)
	}

	return users, nil
}

// MarkSubscriptionReminderSent records that a renewal reminder was sent
// We use payments table with status='reminder_sent' to track this
func (p *PostgresDB) MarkSubscriptionReminderSent(userID int64) error {
	query := `
		INSERT INTO payments (user_id, amount, currency, status, provider, provider_payment_id)
		VALUES ($1, 0, 'XTR', 'reminder_sent', 'system', '')
	`
	_, err := p.db.Exec(query, userID)
	return err
}

// Helper functions for cursor parsing
func splitCursor(cursor string) []string {
	// Find the last underscore that separates timestamp from ID
	for i := len(cursor) - 1; i >= 0; i-- {
		if cursor[i] == '_' {
			return []string{cursor[:i], cursor[i+1:]}
		}
	}
	return nil
}

func parseID(s string) (int64, error) {
	var id int64
	_, err := fmt.Sscanf(s, "%d", &id)
	return id, err
}

// ========================================
// Tags operations (AAA WebApp)
// ========================================

// AddTagToLink adds a tag to a link (idempotent)
func (p *PostgresDB) AddTagToLink(linkID string, tag string) error {
	query := `
		INSERT INTO link_tags (link_id, tag)
		VALUES ($1, $2)
		ON CONFLICT (link_id, tag) DO NOTHING
	`
	_, err := p.db.Exec(query, linkID, tag)
	return err
}

// RemoveTagFromLink removes a tag from a link
func (p *PostgresDB) RemoveTagFromLink(linkID string, tag string) error {
	query := `DELETE FROM link_tags WHERE link_id = $1 AND tag = $2`
	_, err := p.db.Exec(query, linkID, tag)
	return err
}

// SetLinkTags sets all tags for a link (replaces existing)
func (p *PostgresDB) SetLinkTags(linkID string, tags []string) error {
	tx, err := p.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Remove all existing tags
	_, err = tx.Exec(`DELETE FROM link_tags WHERE link_id = $1`, linkID)
	if err != nil {
		return err
	}

	// Add new tags (max 10)
	for i, tag := range tags {
		if i >= 10 {
			break
		}
		_, err = tx.Exec(`INSERT INTO link_tags (link_id, tag) VALUES ($1, $2)`, linkID, tag)
		if err != nil {
			return err
		}
	}

	return tx.Commit()
}

// GetLinkTags returns all tags for a link
func (p *PostgresDB) GetLinkTags(linkID string) ([]string, error) {
	query := `SELECT tag FROM link_tags WHERE link_id = $1 ORDER BY created_at`
	rows, err := p.db.Query(query, linkID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var tags []string
	for rows.Next() {
		var tag string
		if err := rows.Scan(&tag); err != nil {
			return nil, err
		}
		tags = append(tags, tag)
	}
	return tags, rows.Err()
}

// GetUserTags returns all tags used by user with counts
func (p *PostgresDB) GetUserTags(userID int64) ([]TagCount, error) {
	query := `
		SELECT lt.tag, COUNT(*) as count
		FROM link_tags lt
		JOIN links l ON lt.link_id = l.id
		WHERE l.user_id = $1 AND (l.is_deleted = FALSE OR l.is_deleted IS NULL)
		GROUP BY lt.tag
		ORDER BY count DESC, lt.tag
	`
	rows, err := p.db.Query(query, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var tags []TagCount
	for rows.Next() {
		var tc TagCount
		if err := rows.Scan(&tc.Tag, &tc.Count); err != nil {
			return nil, err
		}
		tags = append(tags, tc)
	}
	return tags, rows.Err()
}

// GetUserLinksWithTags retrieves links with their tags
func (p *PostgresDB) GetUserLinksWithTags(userID int64, limit int, cursor string, tag string) ([]*Link, [][]string, string, error) {
	// Parse cursor
	var cursorTime time.Time
	var cursorID string
	if cursor != "" {
		parts := splitCursor(cursor)
		if len(parts) == 2 {
			cursorTime, _ = time.Parse(time.RFC3339, parts[0])
			cursorID = parts[1]
		}
	}

	// Build query based on tag filter
	var rows *sql.Rows
	var err error

	if tag != "" {
		// Filter by tag
		if cursor == "" {
			query := `
				SELECT l.id, l.short_code, l.long_url, l.user_id, l.smart_link_config, l.created_at,
				       l.expires_at, COALESCE(l.is_blocked, FALSE), COALESCE(l.blocked_reason, ''), l.blocked_at
				FROM links l
				JOIN link_tags lt ON l.id = lt.link_id
				WHERE l.user_id = $1 AND lt.tag = $2 AND (l.is_deleted = FALSE OR l.is_deleted IS NULL)
				ORDER BY l.created_at DESC, l.id DESC
				LIMIT $3
			`
			rows, err = p.db.Query(query, userID, tag, limit+1)
		} else {
			query := `
				SELECT l.id, l.short_code, l.long_url, l.user_id, l.smart_link_config, l.created_at,
				       l.expires_at, COALESCE(l.is_blocked, FALSE), COALESCE(l.blocked_reason, ''), l.blocked_at
				FROM links l
				JOIN link_tags lt ON l.id = lt.link_id
				WHERE l.user_id = $1 AND lt.tag = $2 AND (l.is_deleted = FALSE OR l.is_deleted IS NULL)
				AND (l.created_at, l.id) < ($3, $4)
				ORDER BY l.created_at DESC, l.id DESC
				LIMIT $5
			`
			rows, err = p.db.Query(query, userID, tag, cursorTime, cursorID, limit+1)
		}
	} else {
		// No tag filter
		if cursor == "" {
			query := `
				SELECT id, short_code, long_url, user_id, smart_link_config, created_at,
				       expires_at, COALESCE(is_blocked, FALSE), COALESCE(blocked_reason, ''), blocked_at
				FROM links
				WHERE user_id = $1 AND (is_deleted = FALSE OR is_deleted IS NULL)
				ORDER BY created_at DESC, id DESC
				LIMIT $2
			`
			rows, err = p.db.Query(query, userID, limit+1)
		} else {
			query := `
				SELECT id, short_code, long_url, user_id, smart_link_config, created_at,
				       expires_at, COALESCE(is_blocked, FALSE), COALESCE(blocked_reason, ''), blocked_at
				FROM links
				WHERE user_id = $1 AND (is_deleted = FALSE OR is_deleted IS NULL)
				AND (created_at, id) < ($2, $3)
				ORDER BY created_at DESC, id DESC
				LIMIT $4
			`
			rows, err = p.db.Query(query, userID, cursorTime, cursorID, limit+1)
		}
	}
	if err != nil {
		return nil, nil, "", err
	}
	defer rows.Close()

	var links []*Link
	for rows.Next() {
		link := &Link{}
		err := rows.Scan(&link.ID, &link.ShortCode, &link.LongURL, &link.UserID,
			&link.SmartLinkConfig, &link.CreatedAt,
			&link.ExpiresAt, &link.IsBlocked, &link.BlockedReason, &link.BlockedAt)
		if err != nil {
			return nil, nil, "", err
		}
		links = append(links, link)
	}

	// Check for more and build next cursor
	var nextCursor string
	if len(links) > limit {
		links = links[:limit]
		lastLink := links[len(links)-1]
		nextCursor = fmt.Sprintf("%s_%s", lastLink.CreatedAt.Format(time.RFC3339), lastLink.ID)
	}

	// Get tags for each link
	allTags := make([][]string, len(links))
	for i, link := range links {
		tags, err := p.GetLinkTags(link.ID)
		if err != nil {
			return nil, nil, "", err
		}
		allTags[i] = tags
	}

	return links, allTags, nextCursor, nil
}

// EnsureUserTag ensures a tag exists in user's palette
func (p *PostgresDB) EnsureUserTag(userID int64, tag string, color string) error {
	query := `
		INSERT INTO user_tags (user_id, tag, color)
		VALUES ($1, $2, $3)
		ON CONFLICT (user_id, tag) DO UPDATE SET color = EXCLUDED.color
	`
	_, err := p.db.Exec(query, userID, tag, color)
	return err
}

// ========================================
// Admin User Operations
// ========================================

// AdminUser represents an admin user from the database
type AdminUser struct {
	ID            int
	Username      string
	PasswordHash  string
	Email         sql.NullString
	Role          string
	IsActive      bool
	TOTPSecret    sql.NullString
	TOTPEnabled   bool
	BackupCodes   pq.StringArray
	LastLoginAt   sql.NullTime
	LastLoginIP   sql.NullString
	LoginAttempts int
	LockedUntil   sql.NullTime
	CreatedAt     time.Time
}

// GetAdminByUsername retrieves an admin user by username
func (p *PostgresDB) GetAdminByUsername(username string) (*AdminUser, error) {
	admin := &AdminUser{}
	query := `
		SELECT id, username, password_hash, email, role, is_active,
		       totp_secret, totp_enabled, backup_codes,
		       last_login_at, last_login_ip, login_attempts, locked_until, created_at
		FROM admin_users
		WHERE username = $1
	`
	err := p.db.QueryRow(query, username).Scan(
		&admin.ID, &admin.Username, &admin.PasswordHash, &admin.Email, &admin.Role, &admin.IsActive,
		&admin.TOTPSecret, &admin.TOTPEnabled, &admin.BackupCodes,
		&admin.LastLoginAt, &admin.LastLoginIP, &admin.LoginAttempts, &admin.LockedUntil, &admin.CreatedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return admin, nil
}

// GetAdminByID retrieves an admin user by ID
func (p *PostgresDB) GetAdminByID(adminID int) (*AdminUser, error) {
	admin := &AdminUser{}
	query := `
		SELECT id, username, password_hash, email, role, is_active,
		       totp_secret, totp_enabled, backup_codes,
		       last_login_at, last_login_ip, login_attempts, locked_until, created_at
		FROM admin_users
		WHERE id = $1
	`
	err := p.db.QueryRow(query, adminID).Scan(
		&admin.ID, &admin.Username, &admin.PasswordHash, &admin.Email, &admin.Role, &admin.IsActive,
		&admin.TOTPSecret, &admin.TOTPEnabled, &admin.BackupCodes,
		&admin.LastLoginAt, &admin.LastLoginIP, &admin.LoginAttempts, &admin.LockedUntil, &admin.CreatedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return admin, nil
}

// IncrementLoginAttempts increments login attempts for an admin
func (p *PostgresDB) IncrementLoginAttempts(adminID int) error {
	query := `
		UPDATE admin_users
		SET login_attempts = login_attempts + 1,
		    locked_until = CASE WHEN login_attempts >= 4 THEN NOW() + INTERVAL '15 minutes' ELSE locked_until END
		WHERE id = $1
	`
	_, err := p.db.Exec(query, adminID)
	return err
}

// ResetLoginAttempts resets login attempts after successful login
func (p *PostgresDB) ResetLoginAttempts(adminID int) error {
	query := `
		UPDATE admin_users
		SET login_attempts = 0, locked_until = NULL, last_login_at = NOW()
		WHERE id = $1
	`
	_, err := p.db.Exec(query, adminID)
	return err
}

// UpdateAdminLastLogin updates last login info
func (p *PostgresDB) UpdateAdminLastLogin(adminID int, ip string) error {
	query := `
		UPDATE admin_users
		SET last_login_at = NOW(), last_login_ip = $2, login_attempts = 0, locked_until = NULL
		WHERE id = $1
	`
	_, err := p.db.Exec(query, adminID, ip)
	return err
}

// UpdateAdminPassword updates admin password hash
func (p *PostgresDB) UpdateAdminPassword(adminID int, passwordHash string) error {
	query := `UPDATE admin_users SET password_hash = $2, updated_at = NOW() WHERE id = $1`
	_, err := p.db.Exec(query, adminID, passwordHash)
	return err
}

// SaveTOTPSecret saves TOTP secret for an admin (not yet enabled)
func (p *PostgresDB) SaveTOTPSecret(adminID int, secret string) error {
	query := `UPDATE admin_users SET totp_secret = $2, updated_at = NOW() WHERE id = $1`
	_, err := p.db.Exec(query, adminID, secret)
	return err
}

// EnableTOTP enables TOTP for an admin
func (p *PostgresDB) EnableTOTP(adminID int) error {
	query := `UPDATE admin_users SET totp_enabled = true, updated_at = NOW() WHERE id = $1`
	_, err := p.db.Exec(query, adminID)
	return err
}

// DisableTOTP disables TOTP for an admin
func (p *PostgresDB) DisableTOTP(adminID int) error {
	query := `UPDATE admin_users SET totp_enabled = false, totp_secret = NULL, backup_codes = NULL, updated_at = NOW() WHERE id = $1`
	_, err := p.db.Exec(query, adminID)
	return err
}

// SaveBackupCodes saves backup codes for an admin
func (p *PostgresDB) SaveBackupCodes(adminID int, codes []string) error {
	query := `UPDATE admin_users SET backup_codes = $2, updated_at = NOW() WHERE id = $1`
	_, err := p.db.Exec(query, adminID, pq.Array(codes))
	return err
}

// UseBackupCode uses a backup code (removes it from the list)
func (p *PostgresDB) UseBackupCode(adminID int, code string) (bool, error) {
	// Get current codes
	var codes pq.StringArray
	err := p.db.QueryRow(`SELECT backup_codes FROM admin_users WHERE id = $1`, adminID).Scan(&codes)
	if err != nil {
		return false, err
	}

	// Find and remove the code
	found := false
	newCodes := make([]string, 0, len(codes))
	for _, c := range codes {
		if c == code && !found {
			found = true
			continue
		}
		newCodes = append(newCodes, c)
	}

	if !found {
		return false, nil
	}

	// Update codes
	_, err = p.db.Exec(`UPDATE admin_users SET backup_codes = $2, updated_at = NOW() WHERE id = $1`, adminID, pq.Array(newCodes))
	return true, err
}

// ========================================
// Admin Session Operations
// ========================================

// AdminSession represents a session from the database
type AdminSession struct {
	ID             string
	AdminID        int
	IPAddress      sql.NullString
	UserAgent      sql.NullString
	CreatedAt      time.Time
	ExpiresAt      time.Time
	LastActivityAt time.Time
	Is2FAVerified  bool
}

// CreateAdminSession creates a new admin session
func (p *PostgresDB) CreateAdminSession(sessionID string, adminID int, ipAddress, userAgent string, expiresAt time.Time, is2FAVerified bool) error {
	query := `
		INSERT INTO admin_sessions (id, admin_id, ip_address, user_agent, expires_at, is_2fa_verified)
		VALUES ($1, $2, $3, $4, $5, $6)
	`
	_, err := p.db.Exec(query, sessionID, adminID, ipAddress, userAgent, expiresAt, is2FAVerified)
	return err
}

// GetAdminSession retrieves a session by ID
func (p *PostgresDB) GetAdminSession(sessionID string) (*AdminSession, error) {
	session := &AdminSession{}
	query := `
		SELECT id, admin_id, ip_address, user_agent, created_at, expires_at, last_activity_at, is_2fa_verified
		FROM admin_sessions
		WHERE id = $1
	`
	err := p.db.QueryRow(query, sessionID).Scan(
		&session.ID, &session.AdminID, &session.IPAddress, &session.UserAgent,
		&session.CreatedAt, &session.ExpiresAt, &session.LastActivityAt, &session.Is2FAVerified,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return session, nil
}

// UpdateSessionActivity updates last activity timestamp
func (p *PostgresDB) UpdateSessionActivity(sessionID string) error {
	query := `UPDATE admin_sessions SET last_activity_at = NOW() WHERE id = $1`
	_, err := p.db.Exec(query, sessionID)
	return err
}

// MarkSession2FAVerified marks session as 2FA verified
func (p *PostgresDB) MarkSession2FAVerified(sessionID string) error {
	query := `UPDATE admin_sessions SET is_2fa_verified = true WHERE id = $1`
	_, err := p.db.Exec(query, sessionID)
	return err
}

// DeleteAdminSession deletes a session
func (p *PostgresDB) DeleteAdminSession(sessionID string) error {
	query := `DELETE FROM admin_sessions WHERE id = $1`
	_, err := p.db.Exec(query, sessionID)
	return err
}

// DeleteExpiredSessions cleans up expired sessions
func (p *PostgresDB) DeleteExpiredSessions() error {
	query := `DELETE FROM admin_sessions WHERE expires_at < NOW()`
	_, err := p.db.Exec(query)
	return err
}

// ========================================
// Partial Session Operations (for 2FA flow)
// ========================================

// CreatePartialSession creates a partial session for 2FA verification
func (p *PostgresDB) CreatePartialSession(sessionID string, adminID int, ipAddress string, expiresAt time.Time) error {
	query := `
		INSERT INTO admin_partial_sessions (id, admin_id, ip_address, expires_at)
		VALUES ($1, $2, $3, $4)
	`
	_, err := p.db.Exec(query, sessionID, adminID, ipAddress, expiresAt)
	return err
}

// GetPartialSession retrieves a partial session
func (p *PostgresDB) GetPartialSession(sessionID string) (adminID int, ipAddress string, attempts int, err error) {
	query := `
		SELECT admin_id, ip_address, attempts
		FROM admin_partial_sessions
		WHERE id = $1 AND expires_at > NOW()
	`
	err = p.db.QueryRow(query, sessionID).Scan(&adminID, &ipAddress, &attempts)
	if err == sql.ErrNoRows {
		return 0, "", 0, nil
	}
	return
}

// IncrementPartialSessionAttempts increments 2FA attempts
func (p *PostgresDB) IncrementPartialSessionAttempts(sessionID string) error {
	query := `UPDATE admin_partial_sessions SET attempts = attempts + 1 WHERE id = $1`
	_, err := p.db.Exec(query, sessionID)
	return err
}

// DeletePartialSession deletes a partial session
func (p *PostgresDB) DeletePartialSession(sessionID string) error {
	query := `DELETE FROM admin_partial_sessions WHERE id = $1`
	_, err := p.db.Exec(query, sessionID)
	return err
}

// ========================================
// Admin Login History
// ========================================

// LogAdminLogin logs a login attempt
func (p *PostgresDB) LogAdminLogin(adminID int, username string, success bool, failureReason, ipAddress, userAgent string) error {
	query := `
		INSERT INTO admin_login_history (admin_id, username, success, failure_reason, ip_address, user_agent)
		VALUES ($1, $2, $3, $4, $5, $6)
	`
	var adminIDPtr *int
	if adminID > 0 {
		adminIDPtr = &adminID
	}
	_, err := p.db.Exec(query, adminIDPtr, username, success, failureReason, ipAddress, userAgent)
	return err
}

// ========================================
// Audit Log Operations
// ========================================

// InsertAuditLog inserts an entry into the audit log
func (p *PostgresDB) InsertAuditLog(entityType, entityID, action, actorType string, actorID int64, oldState, newState []byte, reason, ipAddress, userAgent string) error {
	query := `
		INSERT INTO audit_log (
			entity_type, entity_id, action,
			actor_type, actor_id,
			old_state, new_state, reason,
			ip_address, user_agent
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
	`
	var actorIDPtr *int64
	if actorID > 0 {
		actorIDPtr = &actorID
	}
	_, err := p.db.Exec(query, entityType, entityID, action, actorType, actorIDPtr, oldState, newState, reason, ipAddress, userAgent)
	return err
}

// GetAuditLog retrieves audit log entries with filters
func (p *PostgresDB) GetAuditLog(limit, offset int, entityType, entityID string, actorID int64) ([]map[string]interface{}, int, error) {
	// Build query with filters
	baseQuery := `FROM audit_log WHERE 1=1`
	args := []interface{}{}
	argNum := 1

	if entityType != "" {
		baseQuery += fmt.Sprintf(" AND entity_type = $%d", argNum)
		args = append(args, entityType)
		argNum++
	}
	if entityID != "" {
		baseQuery += fmt.Sprintf(" AND entity_id = $%d", argNum)
		args = append(args, entityID)
		argNum++
	}
	if actorID > 0 {
		baseQuery += fmt.Sprintf(" AND actor_id = $%d", argNum)
		args = append(args, actorID)
		argNum++
	}

	// Get total count
	var total int
	countQuery := "SELECT COUNT(*) " + baseQuery
	if err := p.db.QueryRow(countQuery, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	// Get results
	selectQuery := `
		SELECT id, entity_type, entity_id, action, actor_type, actor_id,
		       old_state, new_state, reason, ip_address, user_agent, created_at
	` + baseQuery + fmt.Sprintf(" ORDER BY created_at DESC LIMIT $%d OFFSET $%d", argNum, argNum+1)
	args = append(args, limit, offset)

	rows, err := p.db.Query(selectQuery, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var results []map[string]interface{}
	for rows.Next() {
		var (
			id         int64
			entityType string
			entityID   string
			action     string
			actorType  string
			actorID    sql.NullInt64
			oldState   []byte
			newState   []byte
			reason     sql.NullString
			ipAddress  sql.NullString
			userAgent  sql.NullString
			createdAt  time.Time
		)

		if err := rows.Scan(&id, &entityType, &entityID, &action, &actorType, &actorID,
			&oldState, &newState, &reason, &ipAddress, &userAgent, &createdAt); err != nil {
			return nil, 0, err
		}

		entry := map[string]interface{}{
			"id":          id,
			"entity_type": entityType,
			"entity_id":   entityID,
			"action":      action,
			"actor_type":  actorType,
			"actor_id":    actorID.Int64,
			"reason":      reason.String,
			"ip_address":  ipAddress.String,
			"created_at":  createdAt.Format(time.RFC3339),
		}

		// Parse JSON states
		if len(oldState) > 0 {
			var old interface{}
			if json.Unmarshal(oldState, &old) == nil {
				entry["old_state"] = old
			}
		}
		if len(newState) > 0 {
			var new interface{}
			if json.Unmarshal(newState, &new) == nil {
				entry["new_state"] = new
			}
		}

		results = append(results, entry)
	}

	return results, total, nil
}

// ========================================
// Notification Settings Operations
// ========================================

// GetNotificationSettings retrieves user notification preferences
func (p *PostgresDB) GetNotificationSettings(telegramID int64) (*NotificationSettings, error) {
	var settingsJSON []byte
	query := `SELECT notification_settings FROM users WHERE telegram_id = $1`
	err := p.db.QueryRow(query, telegramID).Scan(&settingsJSON)
	if err == sql.ErrNoRows {
		return DefaultNotificationSettings(), nil
	}
	if err != nil {
		return nil, err
	}

	if settingsJSON == nil {
		return DefaultNotificationSettings(), nil
	}

	var settings NotificationSettings
	if err := json.Unmarshal(settingsJSON, &settings); err != nil {
		return DefaultNotificationSettings(), nil
	}
	return &settings, nil
}

// UpdateNotificationSettings saves user notification preferences
func (p *PostgresDB) UpdateNotificationSettings(telegramID int64, settings *NotificationSettings) error {
	settingsJSON, err := json.Marshal(settings)
	if err != nil {
		return fmt.Errorf("failed to marshal notification settings: %w", err)
	}

	query := `UPDATE users SET notification_settings = $1 WHERE telegram_id = $2`
	result, err := p.db.Exec(query, settingsJSON, telegramID)
	if err != nil {
		return err
	}

	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("user not found")
	}
	return nil
}

// GetUsersForNotification returns user IDs who want notifications for event type and optionally match tag
func (p *PostgresDB) GetUsersForNotification(eventType string, linkID *string) ([]int64, error) {
	// Query users who have notifications enabled for this event type
	// Also check tag_filter if link has tags
	query := `
		SELECT u.telegram_id
		FROM users u
		WHERE u.telegram_id > 0
		  AND COALESCE((u.notification_settings->>'enabled')::boolean, true) = true
		  AND COALESCE((u.notification_settings->'events'->>$1)::boolean, false) = true
		  AND (
		      -- No tag filter set (null means all tags)
		      u.notification_settings->>'tag_filter' IS NULL
		      OR u.notification_settings->>'tag_filter' = ''
		      -- OR link has matching tag
		      OR ($2::uuid IS NOT NULL AND EXISTS (
		          SELECT 1 FROM link_tags lt
		          WHERE lt.link_id = $2
		            AND lt.tag = u.notification_settings->>'tag_filter'
		      ))
		  )
	`
	rows, err := p.db.Query(query, eventType, linkID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var userIDs []int64
	for rows.Next() {
		var userID int64
		if err := rows.Scan(&userID); err != nil {
			return nil, err
		}
		userIDs = append(userIDs, userID)
	}
	return userIDs, rows.Err()
}

// IsInQuietHours checks if current time is within user's quiet hours
func (p *PostgresDB) IsInQuietHours(settings *NotificationSettings) bool {
	if settings == nil || settings.QuietHours == nil {
		return false
	}

	currentHour := time.Now().UTC().Hour()
	from := settings.QuietHours.From
	to := settings.QuietHours.To

	// Handle wrap-around (e.g., from 22 to 6)
	if from <= to {
		return currentHour >= from && currentHour < to
	}
	return currentHour >= from || currentHour < to
}

// ========================================
// Campaign Analytics Operations
// ========================================

// IncrementCampaignClick increments campaign click counter with UTM params
func (p *PostgresDB) IncrementCampaignClick(linkID string, date time.Time, utmParams *UTMParams) error {
	query := `SELECT increment_campaign_click($1, $2, $3, $4, $5, $6, $7)`
	_, err := p.db.Exec(query, linkID, date,
		utmParams.Source, utmParams.Medium, utmParams.Campaign,
		utmParams.Content, utmParams.Term)
	return err
}

// GetCampaignStats retrieves campaign statistics for a link
func (p *PostgresDB) GetCampaignStats(shortCode string) (*CampaignStats, error) {
	link, err := p.GetLink(shortCode)
	if err != nil {
		return nil, err
	}
	if link == nil {
		return nil, fmt.Errorf("link not found")
	}

	stats := &CampaignStats{}

	// Total campaign clicks
	err = p.db.QueryRow(`
		SELECT COALESCE(SUM(count), 0) FROM campaign_clicks WHERE link_id = $1
	`, link.ID).Scan(&stats.TotalClicks)
	if err != nil {
		return nil, err
	}

	// By campaign
	rows, err := p.db.Query(`
		SELECT utm_campaign, SUM(count) as total
		FROM campaign_clicks
		WHERE link_id = $1 AND utm_campaign != ''
		GROUP BY utm_campaign
		ORDER BY total DESC
		LIMIT 10
	`, link.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var cb CampaignBreakdown
		if err := rows.Scan(&cb.Name, &cb.Count); err != nil {
			return nil, err
		}
		stats.ByCampaign = append(stats.ByCampaign, cb)
	}

	// By source
	rows, err = p.db.Query(`
		SELECT utm_source, SUM(count) as total
		FROM campaign_clicks
		WHERE link_id = $1 AND utm_source != ''
		GROUP BY utm_source
		ORDER BY total DESC
		LIMIT 10
	`, link.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var sb CampaignBreakdown
		if err := rows.Scan(&sb.Name, &sb.Count); err != nil {
			return nil, err
		}
		stats.BySource = append(stats.BySource, sb)
	}

	// By medium
	rows, err = p.db.Query(`
		SELECT utm_medium, SUM(count) as total
		FROM campaign_clicks
		WHERE link_id = $1 AND utm_medium != ''
		GROUP BY utm_medium
		ORDER BY total DESC
		LIMIT 10
	`, link.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var mb CampaignBreakdown
		if err := rows.Scan(&mb.Name, &mb.Count); err != nil {
			return nil, err
		}
		stats.ByMedium = append(stats.ByMedium, mb)
	}

	return stats, nil
}

// GetUserCampaignOverview retrieves aggregated campaign stats across all user links
func (p *PostgresDB) GetUserCampaignOverview(userID int64) (*UserCampaignOverview, error) {
	overview := &UserCampaignOverview{}

	// Total campaign clicks across all user links
	err := p.db.QueryRow(`
		SELECT COALESCE(SUM(cc.count), 0)
		FROM campaign_clicks cc
		JOIN links l ON cc.link_id = l.id
		WHERE l.user_id = $1
	`, userID).Scan(&overview.TotalClicks)
	if err != nil {
		return nil, err
	}

	// Top campaigns
	rows, err := p.db.Query(`
		SELECT cc.utm_campaign, SUM(cc.count) as total
		FROM campaign_clicks cc
		JOIN links l ON cc.link_id = l.id
		WHERE l.user_id = $1 AND cc.utm_campaign != ''
		GROUP BY cc.utm_campaign
		ORDER BY total DESC
		LIMIT 10
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var cb CampaignBreakdown
		if err := rows.Scan(&cb.Name, &cb.Count); err != nil {
			return nil, err
		}
		overview.TopCampaigns = append(overview.TopCampaigns, cb)
	}

	// Top sources
	rows, err = p.db.Query(`
		SELECT cc.utm_source, SUM(cc.count) as total
		FROM campaign_clicks cc
		JOIN links l ON cc.link_id = l.id
		WHERE l.user_id = $1 AND cc.utm_source != ''
		GROUP BY cc.utm_source
		ORDER BY total DESC
		LIMIT 10
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var sb CampaignBreakdown
		if err := rows.Scan(&sb.Name, &sb.Count); err != nil {
			return nil, err
		}
		overview.TopSources = append(overview.TopSources, sb)
	}

	// Top mediums
	rows, err = p.db.Query(`
		SELECT cc.utm_medium, SUM(cc.count) as total
		FROM campaign_clicks cc
		JOIN links l ON cc.link_id = l.id
		WHERE l.user_id = $1 AND cc.utm_medium != ''
		GROUP BY cc.utm_medium
		ORDER BY total DESC
		LIMIT 10
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var mb CampaignBreakdown
		if err := rows.Scan(&mb.Name, &mb.Count); err != nil {
			return nil, err
		}
		overview.TopMediums = append(overview.TopMediums, mb)
	}

	return overview, nil
}

// ========================================
// UTM Templates Operations
// ========================================

// GetUserUTMTemplates retrieves user's UTM templates
func (p *PostgresDB) GetUserUTMTemplates(userID int64) ([]UTMTemplate, error) {
	query := `
		SELECT id, user_id, name, utm_source, utm_medium, utm_campaign, utm_content, utm_term, created_at
		FROM utm_templates
		WHERE user_id = $1
		ORDER BY name
	`
	rows, err := p.db.Query(query, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var templates []UTMTemplate
	for rows.Next() {
		var t UTMTemplate
		if err := rows.Scan(&t.ID, &t.UserID, &t.Name, &t.UTMSource, &t.UTMMedium,
			&t.UTMCampaign, &t.UTMContent, &t.UTMTerm, &t.CreatedAt); err != nil {
			return nil, err
		}
		templates = append(templates, t)
	}
	return templates, rows.Err()
}

// CreateUTMTemplate creates a new UTM template for user
func (p *PostgresDB) CreateUTMTemplate(template *UTMTemplate) error {
	query := `
		INSERT INTO utm_templates (user_id, name, utm_source, utm_medium, utm_campaign, utm_content, utm_term)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id, created_at
	`
	return p.db.QueryRow(query,
		template.UserID, template.Name,
		template.UTMSource, template.UTMMedium, template.UTMCampaign,
		template.UTMContent, template.UTMTerm,
	).Scan(&template.ID, &template.CreatedAt)
}

// DeleteUTMTemplate deletes a user's UTM template
func (p *PostgresDB) DeleteUTMTemplate(templateID string, userID int64) error {
	query := `DELETE FROM utm_templates WHERE id = $1 AND user_id = $2`
	result, err := p.db.Exec(query, templateID, userID)
	if err != nil {
		return err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("template not found")
	}
	return nil
}
