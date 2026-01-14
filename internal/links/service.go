package links

import (
	"fmt"
	"time"

	"redirectpro/internal/apperror"
	"redirectpro/internal/plans"
	"redirectpro/internal/safebrowsing"
	"redirectpro/internal/shortener"
	"redirectpro/internal/storage"
	"redirectpro/pkg/logger"
)

// Service handles all link creation and validation logic
type Service struct {
	postgres   *storage.PostgresDB
	redis      *storage.RedisClient
	validator  *shortener.Validator
	generator  *shortener.Generator
	safeBrowse *safebrowsing.Client
	logger     *logger.Logger
	baseURL    string
}

// Config holds service configuration
type Config struct {
	Postgres   *storage.PostgresDB
	Redis      *storage.RedisClient
	Validator  *shortener.Validator
	Generator  *shortener.Generator
	SafeBrowse *safebrowsing.Client
	Logger     *logger.Logger
	BaseURL    string
}

// NewService creates a new link service
func NewService(cfg Config) *Service {
	return &Service{
		postgres:   cfg.Postgres,
		redis:      cfg.Redis,
		validator:  cfg.Validator,
		generator:  cfg.Generator,
		safeBrowse: cfg.SafeBrowse,
		logger:     cfg.Logger,
		baseURL:    cfg.BaseURL,
	}
}

// CreateLinkRequest represents a request to create a link
type CreateLinkRequest struct {
	LongURL         string                   `json:"long_url"`
	UserID          int64                    `json:"user_id"`
	SmartLinkConfig *storage.SmartLinkConfig `json:"smart_link_config,omitempty"`
}

// CreateLinkResponse represents the response after creating a link
type CreateLinkResponse struct {
	ShortCode string     `json:"short_code"`
	ShortURL  string     `json:"short_url"`
	LongURL   string     `json:"long_url"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

// CreateLinkError is an alias for apperror.AppError for backward compatibility
// Deprecated: Use apperror.AppError directly
type CreateLinkError = apperror.AppError

// CreateLink creates a new short link with all validations
func (s *Service) CreateLink(req CreateLinkRequest) (*CreateLinkResponse, error) {
	// 1. Validate URL format
	if err := s.validator.ValidateURL(req.LongURL); err != nil {
		return nil, apperror.URLInvalid(err.Error())
	}

	// 2. Normalize URL
	normalizedURL, err := s.validator.NormalizeURL(req.LongURL)
	if err != nil {
		return nil, apperror.URLInvalid("не удалось нормализовать URL")
	}

	// 3. Check URL safety with Google Safe Browsing (with cache)
	if err := s.checkURLSafety(normalizedURL); err != nil {
		return nil, err
	}

	// 4. Check user limits
	if req.UserID > 0 {
		user, err := s.postgres.GetUser(req.UserID)
		if err != nil {
			s.logger.Error("Failed to get user: %v", err)
		}

		// Check if user is blocked
		if user != nil && user.IsBlocked {
			if user.BlockType == "full" {
				return nil, apperror.UserBlocked(user.BlockedReason)
			}
			return nil, apperror.UserBlockedSoft(user.BlockedReason)
		}

		linksUsed, _ := s.postgres.CountUserLinks(req.UserID)

		// Determine limit based on subscription (using plans package as source of truth)
		var planType plans.PlanType
		if user != nil {
			planType = plans.GetUserPlanType(user.SubscriptionType, user.SubscriptionUntil)
		} else {
			planType = plans.Free
		}
		limits := plans.GetLimits(planType)

		if int(linksUsed) >= limits.Links {
			return nil, apperror.LimitExceeded(int(linksUsed), limits.Links)
		}
	}

	// 5. Validate SmartLinkConfig URLs if provided
	if req.SmartLinkConfig != nil {
		if err := s.validateSmartLinkConfig(req.SmartLinkConfig, normalizedURL); err != nil {
			return nil, err
		}
	}

	// 6. Generate short code with collision detection
	shortCode, err := s.generateUniqueShortCode()
	if err != nil {
		return nil, apperror.GenerationFailed()
	}

	// 7. Set expiration based on subscription (using plans package as source of truth)
	var expiresAt *time.Time
	if req.UserID > 0 {
		user, _ := s.postgres.GetUser(req.UserID)
		var planType plans.PlanType
		if user != nil {
			planType = plans.GetUserPlanType(user.SubscriptionType, user.SubscriptionUntil)
		} else {
			planType = plans.Free
		}
		limits := plans.GetLimits(planType)
		if limits.TTL > 0 {
			exp := time.Now().Add(limits.TTL)
			expiresAt = &exp
		}
	}

	// 8. Create link in database
	link := &storage.Link{
		ShortCode:       shortCode,
		LongURL:         normalizedURL,
		UserID:          req.UserID,
		SmartLinkConfig: req.SmartLinkConfig,
		ExpiresAt:       expiresAt,
	}

	if err := s.postgres.CreateLink(link); err != nil {
		s.logger.Error("Failed to create link: %v", err)
		return nil, apperror.DBError(err)
	}

	// 9. Cache in Redis
	if s.redis != nil {
		_ = s.redis.SetLink(shortCode, &storage.LinkCache{
			LongURL:         link.LongURL,
			UserID:          link.UserID,
			SmartLinkConfig: link.SmartLinkConfig,
		})
		_ = s.redis.SetShortCodeUsed(shortCode)
	}

	// 10. Create event for user
	if req.UserID > 0 {
		if err := s.postgres.CreateEvent(
			req.UserID,
			&link.ID,
			storage.EventTypeCreated,
			storage.EventSeverityInfo,
			fmt.Sprintf("Ссылка %s создана", shortCode),
			nil,
			nil,
		); err != nil {
			s.logger.Error("Failed to create event for link %s: %v", shortCode, err)
		}

		// 11. Check if user is approaching link limit (80%)
		s.checkLimitWarning(req.UserID)
	}

	return &CreateLinkResponse{
		ShortCode: shortCode,
		ShortURL:  s.baseURL + "/" + shortCode,
		LongURL:   normalizedURL,
		CreatedAt: link.CreatedAt,
		ExpiresAt: expiresAt,
	}, nil
}

// checkURLSafety checks URL safety using Google Safe Browsing API with caching
func (s *Service) checkURLSafety(url string) error {
	if s.safeBrowse == nil {
		return nil // Skip if no Safe Browsing client configured
	}

	// 1. Check Redis cache first
	if s.redis != nil {
		cached, err := s.redis.GetSafeBrowsingCache(url)
		if err == nil && cached != nil {
			s.logger.Info("Safe Browsing cache hit for %s", url)
			if !cached.IsSafe {
				return apperror.URLUnsafe(cached.Threat)
			}
			return nil
		}
	}

	// 2. Query Safe Browsing API
	isSafe, threat, err := s.safeBrowse.CheckURL(url)
	if err != nil {
		s.logger.Error("Safe Browsing check failed: %v", err)
		// Continue on error (graceful degradation)
		return nil
	}

	// 3. Cache the result (24 hours TTL)
	if s.redis != nil {
		if err := s.redis.SetSafeBrowsingCache(url, isSafe, threat); err != nil {
			s.logger.Error("Failed to cache Safe Browsing result: %v", err)
		}
	}

	if !isSafe {
		s.logger.Warn("Blocked unsafe URL: %s (threat: %s)", url, threat)
		return apperror.URLUnsafe(threat)
	}

	return nil
}

// validateSmartLinkConfig validates all URLs in SmartLinkConfig
func (s *Service) validateSmartLinkConfig(config *storage.SmartLinkConfig, defaultURL string) error {
	// Validate iOS URL
	if config.IOSUrl != "" {
		if err := s.validator.ValidateURL(config.IOSUrl); err != nil {
			return apperror.SmartLinkInvalid("неверный iOS URL")
		}
		// Check iOS URL safety
		if err := s.checkURLSafety(config.IOSUrl); err != nil {
			return err
		}
	}

	// Validate Android URL
	if config.AndroidUrl != "" {
		if err := s.validator.ValidateURL(config.AndroidUrl); err != nil {
			return apperror.SmartLinkInvalid("неверный Android URL")
		}
		// Check Android URL safety
		if err := s.checkURLSafety(config.AndroidUrl); err != nil {
			return err
		}
	}

	// Validate GeoTargets
	if config.GeoTargets != nil {
		for countryCode, geoURL := range config.GeoTargets {
			// Validate country code (2 uppercase letters)
			if len(countryCode) != 2 {
				return apperror.GeoInvalid(countryCode)
			}
			// Validate URL
			if geoURL != "" {
				if err := s.validator.ValidateURL(geoURL); err != nil {
					return apperror.SmartLinkInvalid(fmt.Sprintf("неверный URL для %s", countryCode))
				}
				// Check geo URL safety
				if err := s.checkURLSafety(geoURL); err != nil {
					return err
				}
			}
		}
	}

	// Set default URL if not provided
	if config.DefaultUrl == "" {
		config.DefaultUrl = defaultURL
	}

	return nil
}

// generateUniqueShortCode generates a unique short code
func (s *Service) generateUniqueShortCode() (string, error) {
	maxAttempts := 5
	for i := 0; i < maxAttempts; i++ {
		code, err := s.generator.Generate()
		if err != nil {
			continue
		}

		// Check in Redis first (faster)
		if s.redis != nil {
			used, _ := s.redis.IsShortCodeUsed(code)
			if used {
				continue
			}
		}

		// Double-check in database
		existing, _ := s.postgres.GetLink(code)
		if existing == nil {
			return code, nil
		}
	}

	return "", fmt.Errorf("failed to generate unique short code after %d attempts", maxAttempts)
}

// GetErrorCode extracts error code from AppError
// Deprecated: Use apperror.GetCode directly
func GetErrorCode(err error) string {
	return string(apperror.GetCode(err))
}

// UpdateLinkRequest represents a request to update a link
type UpdateLinkRequest struct {
	ShortCode       string
	UserID          int64
	LongURL         *string                  // optional, nil means don't update
	SmartLinkConfig *storage.SmartLinkConfig // optional, nil means don't update
}

// UpdateLink updates an existing link with Safe Browsing validation
func (s *Service) UpdateLink(req UpdateLinkRequest) error {
	// 1. Get existing link
	link, err := s.postgres.GetLink(req.ShortCode)
	if err != nil || link == nil {
		return apperror.LinkNotFound()
	}

	// 2. Check ownership
	if link.UserID != req.UserID {
		return apperror.AccessDenied()
	}

	// 3. Check if link is deleted
	if link.IsDeleted {
		return apperror.LinkDeleted()
	}

	// 4. Validate and update LongURL if provided
	if req.LongURL != nil && *req.LongURL != "" {
		// Validate URL format
		if err := s.validator.ValidateURL(*req.LongURL); err != nil {
			return apperror.URLInvalid(err.Error())
		}

		// Normalize URL
		normalizedURL, err := s.validator.NormalizeURL(*req.LongURL)
		if err != nil {
			return apperror.URLInvalid("не удалось нормализовать URL")
		}

		// Check URL safety
		if err := s.checkURLSafety(normalizedURL); err != nil {
			return err
		}

		link.LongURL = normalizedURL
	}

	// 5. Validate and update SmartLinkConfig if provided
	if req.SmartLinkConfig != nil {
		if err := s.validateSmartLinkConfig(req.SmartLinkConfig, link.LongURL); err != nil {
			return err
		}
		link.SmartLinkConfig = req.SmartLinkConfig
	}

	// 6. Update in database
	if err := s.postgres.UpdateLink(link); err != nil {
		s.logger.Error("Failed to update link: %v", err)
		return apperror.DBError(err)
	}

	// 7. Update Redis cache
	if s.redis != nil {
		_ = s.redis.SetLink(req.ShortCode, &storage.LinkCache{
			LongURL:         link.LongURL,
			UserID:          link.UserID,
			SmartLinkConfig: link.SmartLinkConfig,
		})
	}

	// 8. Create event
	if err := s.postgres.CreateEvent(
		req.UserID,
		&link.ID,
		storage.EventTypeUpdated,
		storage.EventSeverityInfo,
		fmt.Sprintf("Ссылка %s обновлена", req.ShortCode),
		nil,
		nil,
	); err != nil {
		s.logger.Error("Failed to create event for link %s: %v", req.ShortCode, err)
	}

	return nil
}

// SoftDeleteLink performs soft delete on a link
func (s *Service) SoftDeleteLink(shortCode string, userID int64) error {
	// 1. Get existing link
	link, err := s.postgres.GetLink(shortCode)
	if err != nil || link == nil {
		return apperror.LinkNotFound()
	}

	// 2. Check ownership
	if link.UserID != userID {
		return apperror.AccessDenied()
	}

	// 3. Check if already deleted
	if link.IsDeleted {
		return apperror.AlreadyDeleted()
	}

	// 4. Soft delete in database
	if err := s.postgres.SoftDeleteLinkByCode(shortCode); err != nil {
		s.logger.Error("Failed to soft delete link: %v", err)
		return apperror.DBError(err)
	}

	// 5. Remove from Redis cache
	if s.redis != nil {
		_ = s.redis.DeleteLink(shortCode)
	}

	// 6. Create event
	if err := s.postgres.CreateEvent(
		userID,
		&link.ID,
		storage.EventTypeDeleted,
		storage.EventSeverityInfo,
		fmt.Sprintf("Ссылка %s удалена", shortCode),
		nil,
		nil,
	); err != nil {
		s.logger.Error("Failed to create delete event: %v", err)
	}

	return nil
}

// RestoreLink restores a soft-deleted link
func (s *Service) RestoreLink(shortCode string, userID int64) error {
	// 1. Get existing link (including deleted)
	link, err := s.postgres.GetLinkIncludingDeleted(shortCode)
	if err != nil || link == nil {
		return apperror.LinkNotFound()
	}

	// 2. Check ownership
	if link.UserID != userID {
		return apperror.AccessDenied()
	}

	// 3. Check if not deleted
	if !link.IsDeleted {
		return apperror.NotDeleted()
	}

	// 4. Restore in database
	if err := s.postgres.RestoreLinkByCode(shortCode); err != nil {
		s.logger.Error("Failed to restore link: %v", err)
		return apperror.DBError(err)
	}

	// 5. Add back to Redis cache
	if s.redis != nil {
		_ = s.redis.SetLink(shortCode, &storage.LinkCache{
			LongURL:         link.LongURL,
			UserID:          link.UserID,
			SmartLinkConfig: link.SmartLinkConfig,
		})
	}

	// 6. Create event
	if err := s.postgres.CreateEvent(
		userID,
		&link.ID,
		storage.EventTypeRestored,
		storage.EventSeverityInfo,
		fmt.Sprintf("Ссылка %s восстановлена", shortCode),
		nil,
		nil,
	); err != nil {
		s.logger.Error("Failed to create restore event for link %s: %v", shortCode, err)
	}

	return nil
}

// GetLink retrieves a link with ownership check
func (s *Service) GetLink(shortCode string, userID int64) (*storage.Link, error) {
	link, err := s.postgres.GetLink(shortCode)
	if err != nil || link == nil {
		return nil, apperror.LinkNotFound()
	}

	if link.UserID != userID {
		return nil, apperror.AccessDenied()
	}

	return link, nil
}

// checkLimitWarning checks if user is approaching link limit and creates warning event
func (s *Service) checkLimitWarning(userID int64) {
	user, err := s.postgres.GetUser(userID)
	if err != nil {
		return
	}

	linksUsed, _ := s.postgres.CountUserLinks(userID)

	// Determine limit based on subscription (using plans package as source of truth)
	var planType plans.PlanType
	if user != nil {
		planType = plans.GetUserPlanType(user.SubscriptionType, user.SubscriptionUntil)
	} else {
		planType = plans.Free
	}
	limits := plans.GetLimits(planType)
	linkLimit := limits.Links

	// Calculate percentage
	usagePercent := float64(linksUsed) / float64(linkLimit) * 100

	// Create warning at 80%, 90%, 95%
	warningThresholds := []int{80, 90, 95}
	for _, threshold := range warningThresholds {
		if int(usagePercent) >= threshold && int(usagePercent) < threshold+5 {
			// Use dedupe key to prevent spam (one warning per threshold per day)
			dedupeKey := fmt.Sprintf("limit_warn:%d:%d:%s", userID, threshold, time.Now().Format("20060102"))
			_ = s.postgres.CreateEvent(
				userID,
				nil, // No specific link
				storage.EventTypeLimitWarn,
				storage.EventSeverityWarning,
				fmt.Sprintf("Использовано %d%% лимита (%d/%d)", threshold, linksUsed, linkLimit),
				map[string]interface{}{
					"used":      linksUsed,
					"limit":     linkLimit,
					"percent":   threshold,
					"is_premium": plans.IsPremium(planType),
				},
				&dedupeKey,
			)
			break
		}
	}
}
