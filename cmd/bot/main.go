package main

import (
	"os"
	"os/signal"
	"syscall"

	"redirectpro/internal/bot"
	"redirectpro/internal/config"
	"redirectpro/internal/links"
	"redirectpro/internal/safebrowsing"
	"redirectpro/internal/shortener"
	"redirectpro/internal/storage"
	"redirectpro/pkg/logger"
)

func main() {
	// Initialize logger
	log := logger.New("bot-main")
	log.Info("Starting Link19 Telegram Bot...")

	// Load configuration
	cfg, err := config.Load()
	if err != nil {
		log.Fatal("Failed to load configuration: %v", err)
	}

	log.Info("Environment: %s", cfg.Environment)

	// Connect to PostgreSQL
	postgres, err := storage.NewPostgresDB(cfg.PostgresURL)
	if err != nil {
		log.Fatal("Failed to connect to PostgreSQL: %v", err)
	}
	defer postgres.Close()
	log.Info("Connected to PostgreSQL")

	// Connect to Redis
	redis, err := storage.NewRedisClient(cfg.RedisURL, cfg.RedisPassword)
	if err != nil {
		log.Fatal("Failed to connect to Redis: %v", err)
	}
	defer redis.Close()
	log.Info("Connected to Redis")

	// Create bot
	telegramBot, err := bot.New(cfg, postgres, redis)
	if err != nil {
		log.Fatal("Failed to create bot: %v", err)
	}

	// Initialize LinkService for unified link operations
	linkService := links.NewService(links.Config{
		Postgres:   postgres,
		Redis:      redis,
		Validator:  shortener.NewValidator(),
		Generator:  shortener.NewGenerator(),
		SafeBrowse: safebrowsing.NewClient(cfg.SafeBrowsingAPIKey),
		Logger:     logger.New("links"),
		BaseURL:    cfg.GetBaseURL(),
	})
	telegramBot.SetLinkService(linkService)
	log.Info("LinkService configured for bot")

	// Start bot in goroutine
	go func() {
		if err := telegramBot.Start(); err != nil {
			log.Fatal("Bot error: %v", err)
		}
	}()

	log.Info("Bot started successfully")

	// Graceful shutdown
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	log.Info("Shutting down bot...")
	telegramBot.Stop()
	log.Info("Bot stopped")
}
