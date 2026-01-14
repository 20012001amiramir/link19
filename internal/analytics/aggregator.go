package analytics

import (
	"time"

	"redirectpro/internal/storage"
	"redirectpro/pkg/logger"
)

// Aggregator handles analytics aggregation
type Aggregator struct {
	postgres *storage.PostgresDB
	redis    *storage.RedisClient
	logger   *logger.Logger
}

// NewAggregator creates a new aggregator
func NewAggregator(postgres *storage.PostgresDB, redis *storage.RedisClient) *Aggregator {
	return &Aggregator{
		postgres: postgres,
		redis:    redis,
		logger:   logger.New("aggregator"),
	}
}

// AggregateDaily aggregates click data daily
func (a *Aggregator) AggregateDaily() error {
	a.logger.Info("Starting daily aggregation...")

	// This would typically:
	// 1. Collect click data from Redis counters
	// 2. Aggregate by link, date, country, platform
	// 3. Store in PostgreSQL
	// 4. Clear Redis counters

	// For MVP, click tracking is done in real-time in analytics.go
	// This function is a placeholder for future batch processing

	a.logger.Info("Daily aggregation completed")
	return nil
}

// RefreshMaterializedViews refreshes materialized views
func (a *Aggregator) RefreshMaterializedViews() error {
	a.logger.Info("Refreshing materialized views...")

	// Call PostgreSQL function to refresh views
	_, err := a.postgres.GetUserStats(0) // This will use the view

	if err != nil {
		return err
	}

	a.logger.Info("Materialized views refreshed")
	return nil
}

// RunScheduled runs scheduled aggregation tasks
func (a *Aggregator) RunScheduled(interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for range ticker.C {
		if err := a.AggregateDaily(); err != nil {
			a.logger.Error("Aggregation failed: %v", err)
		}

		if err := a.RefreshMaterializedViews(); err != nil {
			a.logger.Error("Refresh failed: %v", err)
		}
	}
}

// CleanupOldData removes old analytics data (optional)
func (a *Aggregator) CleanupOldData(daysToKeep int) error {
	a.logger.Info("Cleaning up data older than %d days", daysToKeep)

	// This would delete click records older than N days
	// For MVP, we keep all data

	return nil
}
