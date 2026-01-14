package admin

import (
	"database/sql"
	"time"
)

// OverviewStats contains general statistics
type OverviewStats struct {
	TotalUsers       int     `json:"total_users"`
	TotalLinks       int     `json:"total_links"`
	TotalClicks      int     `json:"total_clicks"`
	TotalRevenue     float64 `json:"total_revenue"`
	PremiumUsers     int     `json:"premium_users"`
	LinksToday       int     `json:"links_today"`
	ClicksToday      int     `json:"clicks_today"`
	NewUsersToday    int     `json:"new_users_today"`
	ActiveUsersWeek  int     `json:"active_users_week"`
}

// AdminLink represents a link with owner info for admin view
type AdminLink struct {
	ID            string     `json:"id"`
	ShortCode     string     `json:"short_code"`
	LongURL       string     `json:"long_url"`
	UserID        int64      `json:"user_id"`
	Username      string     `json:"username"`
	TotalClicks   int        `json:"total_clicks"`
	CreatedAt     time.Time  `json:"created_at"`
	ExpiresAt     *time.Time `json:"expires_at,omitempty"`
	IsBlocked     bool       `json:"is_blocked"`
	BlockedReason *string    `json:"blocked_reason,omitempty"`
}

// AdminUser represents a user for admin view
type AdminUser struct {
	TelegramID        int64      `json:"telegram_id"`
	Username          string     `json:"username"`
	SubscriptionType  string     `json:"subscription_type"`
	SubscriptionUntil *time.Time `json:"subscription_until"`
	TotalLinks        int        `json:"total_links"`
	TotalClicks       int        `json:"total_clicks"`
	CreatedAt         time.Time  `json:"created_at"`
	IsBlocked         bool       `json:"is_blocked"`
	BlockType         *string    `json:"block_type,omitempty"`
	BlockedReason     *string    `json:"blocked_reason,omitempty"`
}

// PlatformStats contains click statistics by platform
type PlatformStats struct {
	Platform string `json:"platform"`
	Count    int    `json:"count"`
}

// CountryStats contains click statistics by country
type CountryStats struct {
	Country string `json:"country"`
	Count   int    `json:"count"`
}

// Queries provides admin database queries
type Queries struct {
	db *sql.DB
}

// NewQueries creates a new Queries instance
func NewQueries(db *sql.DB) *Queries {
	return &Queries{db: db}
}

// GetOverviewStats retrieves general overview statistics
func (q *Queries) GetOverviewStats() (*OverviewStats, error) {
	stats := &OverviewStats{}

	// Total users
	err := q.db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&stats.TotalUsers)
	if err != nil {
		return nil, err
	}

	// Total links
	err = q.db.QueryRow(`SELECT COUNT(*) FROM links`).Scan(&stats.TotalLinks)
	if err != nil {
		return nil, err
	}

	// Total clicks
	err = q.db.QueryRow(`SELECT COALESCE(SUM(count), 0) FROM clicks`).Scan(&stats.TotalClicks)
	if err != nil {
		return nil, err
	}

	// Total revenue (completed payments)
	err = q.db.QueryRow(`SELECT COALESCE(SUM(amount), 0) FROM payments WHERE status = 'completed'`).Scan(&stats.TotalRevenue)
	if err != nil {
		return nil, err
	}

	// Premium users
	err = q.db.QueryRow(`SELECT COUNT(*) FROM users WHERE subscription_type = 'premium' AND subscription_until > NOW()`).Scan(&stats.PremiumUsers)
	if err != nil {
		return nil, err
	}

	// Links created today
	err = q.db.QueryRow(`SELECT COUNT(*) FROM links WHERE created_at >= CURRENT_DATE`).Scan(&stats.LinksToday)
	if err != nil {
		return nil, err
	}

	// Clicks today
	err = q.db.QueryRow(`SELECT COALESCE(SUM(count), 0) FROM clicks WHERE date = CURRENT_DATE`).Scan(&stats.ClicksToday)
	if err != nil {
		return nil, err
	}

	// New users today
	err = q.db.QueryRow(`SELECT COUNT(*) FROM users WHERE created_at >= CURRENT_DATE`).Scan(&stats.NewUsersToday)
	if err != nil {
		return nil, err
	}

	// Active users this week (created links)
	err = q.db.QueryRow(`SELECT COUNT(DISTINCT user_id) FROM links WHERE created_at >= CURRENT_DATE - INTERVAL '7 days'`).Scan(&stats.ActiveUsersWeek)
	if err != nil {
		return nil, err
	}

	return stats, nil
}

// GetRecentLinks retrieves recently created links with pagination
func (q *Queries) GetRecentLinks(limit, offset int) ([]*AdminLink, int, error) {
	// Get total count
	var total int
	err := q.db.QueryRow(`SELECT COUNT(*) FROM links`).Scan(&total)
	if err != nil {
		return nil, 0, err
	}

	query := `
		SELECT
			l.id,
			l.short_code,
			l.long_url,
			l.user_id,
			COALESCE(u.username, '') as username,
			COALESCE((SELECT SUM(count) FROM clicks WHERE link_id = l.id), 0) as total_clicks,
			l.created_at,
			l.expires_at,
			COALESCE(l.is_blocked, false),
			l.blocked_reason
		FROM links l
		LEFT JOIN users u ON l.user_id = u.telegram_id
		ORDER BY l.created_at DESC
		LIMIT $1 OFFSET $2
	`

	rows, err := q.db.Query(query, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var links []*AdminLink
	for rows.Next() {
		link := &AdminLink{}
		err := rows.Scan(
			&link.ID, &link.ShortCode, &link.LongURL, &link.UserID,
			&link.Username, &link.TotalClicks, &link.CreatedAt,
			&link.ExpiresAt, &link.IsBlocked, &link.BlockedReason,
		)
		if err != nil {
			return nil, 0, err
		}
		links = append(links, link)
	}

	return links, total, rows.Err()
}

// GetTopLinks retrieves top links by click count
func (q *Queries) GetTopLinks(limit int) ([]*AdminLink, error) {
	query := `
		SELECT
			l.id,
			l.short_code,
			l.long_url,
			l.user_id,
			COALESCE(u.username, '') as username,
			COALESCE((SELECT SUM(count) FROM clicks WHERE link_id = l.id), 0) as total_clicks,
			l.created_at,
			l.expires_at,
			COALESCE(l.is_blocked, false),
			l.blocked_reason
		FROM links l
		LEFT JOIN users u ON l.user_id = u.telegram_id
		ORDER BY total_clicks DESC
		LIMIT $1
	`

	rows, err := q.db.Query(query, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var links []*AdminLink
	for rows.Next() {
		link := &AdminLink{}
		err := rows.Scan(
			&link.ID, &link.ShortCode, &link.LongURL, &link.UserID,
			&link.Username, &link.TotalClicks, &link.CreatedAt,
			&link.ExpiresAt, &link.IsBlocked, &link.BlockedReason,
		)
		if err != nil {
			return nil, err
		}
		links = append(links, link)
	}

	return links, rows.Err()
}

// GetUsers retrieves users with their statistics
func (q *Queries) GetUsers(limit, offset int) ([]*AdminUser, int, error) {
	// Get total count
	var total int
	err := q.db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&total)
	if err != nil {
		return nil, 0, err
	}

	query := `
		SELECT
			u.telegram_id,
			COALESCE(u.username, '') as username,
			u.subscription_type,
			u.subscription_until,
			COALESCE(us.total_links, 0) as total_links,
			COALESCE(us.total_clicks, 0) as total_clicks,
			u.created_at,
			COALESCE(u.is_blocked, false),
			u.block_type,
			u.blocked_reason
		FROM users u
		LEFT JOIN user_stats us ON u.telegram_id = us.telegram_id
		ORDER BY u.created_at DESC
		LIMIT $1 OFFSET $2
	`

	rows, err := q.db.Query(query, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var users []*AdminUser
	for rows.Next() {
		user := &AdminUser{}
		err := rows.Scan(
			&user.TelegramID, &user.Username, &user.SubscriptionType,
			&user.SubscriptionUntil, &user.TotalLinks, &user.TotalClicks,
			&user.CreatedAt, &user.IsBlocked, &user.BlockType, &user.BlockedReason,
		)
		if err != nil {
			return nil, 0, err
		}
		users = append(users, user)
	}

	return users, total, rows.Err()
}

// GetClicksByPlatform retrieves click statistics grouped by platform
func (q *Queries) GetClicksByPlatform() ([]*PlatformStats, error) {
	query := `
		SELECT platform, SUM(count) as count
		FROM clicks
		GROUP BY platform
		ORDER BY count DESC
	`

	rows, err := q.db.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var stats []*PlatformStats
	for rows.Next() {
		s := &PlatformStats{}
		if err := rows.Scan(&s.Platform, &s.Count); err != nil {
			return nil, err
		}
		stats = append(stats, s)
	}

	return stats, rows.Err()
}

// GetClicksByCountry retrieves click statistics grouped by country
func (q *Queries) GetClicksByCountry(limit int) ([]*CountryStats, error) {
	query := `
		SELECT country, SUM(count) as count
		FROM clicks
		GROUP BY country
		ORDER BY count DESC
		LIMIT $1
	`

	rows, err := q.db.Query(query, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var stats []*CountryStats
	for rows.Next() {
		s := &CountryStats{}
		if err := rows.Scan(&s.Country, &s.Count); err != nil {
			return nil, err
		}
		stats = append(stats, s)
	}

	return stats, rows.Err()
}
