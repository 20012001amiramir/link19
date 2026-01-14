package main

import (
	"database/sql"
	"log"
	"os"
	"path/filepath"
	"sort"

	_ "github.com/lib/pq"
	"redirectpro/internal/config"
)

func main() {
	// Load configuration
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("Failed to load config: %v", err)
	}

	// Connect to database
	db, err := sql.Open("postgres", cfg.PostgresURL)
	if err != nil {
		log.Fatalf("Failed to connect to database: %v", err)
	}
	defer db.Close()

	// Test connection
	if err := db.Ping(); err != nil {
		log.Fatalf("Failed to ping database: %v", err)
	}

	log.Println("Connected to PostgreSQL")

	// Create migrations table if not exists
	if err := createMigrationsTable(db); err != nil {
		log.Fatalf("Failed to create migrations table: %v", err)
	}

	// Get migration files
	migrationsDir := "migrations"
	files, err := getMigrationFiles(migrationsDir)
	if err != nil {
		log.Fatalf("Failed to read migrations directory: %v", err)
	}

	if len(files) == 0 {
		log.Println("No migration files found")
		return
	}

	// Run migrations
	for _, file := range files {
		if err := runMigration(db, filepath.Join(migrationsDir, file)); err != nil {
			log.Fatalf("Failed to run migration %s: %v", file, err)
		}
	}

	log.Println("All migrations completed successfully")
}

func createMigrationsTable(db *sql.DB) error {
	query := `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version VARCHAR(255) PRIMARY KEY,
			applied_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
		)
	`
	_, err := db.Exec(query)
	return err
}

func getMigrationFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	var files []string
	for _, entry := range entries {
		if !entry.IsDir() && filepath.Ext(entry.Name()) == ".sql" {
			files = append(files, entry.Name())
		}
	}

	sort.Strings(files)
	return files, nil
}

func runMigration(db *sql.DB, filepath string) error {
	// Check if migration already applied
	filename := filepath[len(filepath)-len(filepath)+len("migrations/"):]
	var exists bool
	err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version = $1)", filename).Scan(&exists)
	if err != nil {
		return err
	}

	if exists {
		log.Printf("Migration %s already applied, skipping", filename)
		return nil
	}

	// Read migration file
	content, err := os.ReadFile(filepath)
	if err != nil {
		return err
	}

	// Execute migration
	log.Printf("Running migration: %s", filename)
	if _, err := db.Exec(string(content)); err != nil {
		return err
	}

	// Record migration
	_, err = db.Exec("INSERT INTO schema_migrations (version) VALUES ($1)", filename)
	if err != nil {
		return err
	}

	log.Printf("Migration %s completed", filename)
	return nil
}
