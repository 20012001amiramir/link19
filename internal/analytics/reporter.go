package analytics

import (
	"time"

	"redirectpro/internal/storage"
)

// Reporter generates analytics reports
type Reporter struct {
	postgres *storage.PostgresDB
}

// NewReporter creates a new reporter
func NewReporter(postgres *storage.PostgresDB) *Reporter {
	return &Reporter{
		postgres: postgres,
	}
}

// DailyReport represents daily analytics report
type DailyReport struct {
	Date        time.Time
	TotalClicks int
	TotalLinks  int
	NewLinks    int
	NewUsers    int
	TopLinks    []TopLink
}

// TopLink represents a top performing link
type TopLink struct {
	ShortCode string
	Clicks    int
	URL       string
}

// GenerateDailyReport generates daily report
func (r *Reporter) GenerateDailyReport(date time.Time) (*DailyReport, error) {
	// Placeholder for daily reporting
	// In production, this would query aggregated data
	return &DailyReport{
		Date: date,
	}, nil
}

// GetUserReport generates user-specific report
func (r *Reporter) GetUserReport(userID int64) (*storage.UserStats, error) {
	return r.postgres.GetUserStats(userID)
}

// ExportToCSV exports analytics to CSV (future feature)
func (r *Reporter) ExportToCSV(userID int64) ([]byte, error) {
	// Placeholder for CSV export
	return nil, nil
}
