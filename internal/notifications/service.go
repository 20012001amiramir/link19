package notifications

import (
	"fmt"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"redirectpro/internal/storage"
	"redirectpro/pkg/logger"
)

// BotAPI interface for sending messages
type BotAPI interface {
	Send(c tgbotapi.Chattable) (tgbotapi.Message, error)
}

// Service handles sending notifications to users
type Service struct {
	postgres *storage.PostgresDB
	bot      BotAPI
	logger   *logger.Logger
	baseURL  string
}

// New creates a new notification service
func New(postgres *storage.PostgresDB, bot BotAPI, baseURL string) *Service {
	return &Service{
		postgres: postgres,
		bot:      bot,
		logger:   logger.New("notifications"),
		baseURL:  baseURL,
	}
}

// NotifyEvent sends Telegram notification for an event if user has it enabled
func (s *Service) NotifyEvent(event *storage.UserEvent, link *storage.Link) error {
	if s.bot == nil {
		s.logger.Debug("Bot not configured, skipping notification")
		return nil
	}

	// Get user notification settings
	settings, err := s.postgres.GetNotificationSettings(event.UserID)
	if err != nil {
		s.logger.Error("Failed to get notification settings for user %d: %v", event.UserID, err)
		return err
	}

	// Check if notifications are enabled
	if settings == nil || !settings.Enabled {
		s.logger.Debug("Notifications disabled for user %d", event.UserID)
		return nil
	}

	// Check if event type is enabled
	if enabled, ok := settings.Events[event.EventType]; !ok || !enabled {
		s.logger.Debug("Event type %s not enabled for user %d", event.EventType, event.UserID)
		return nil
	}

	// Check tag filter (if link has tags)
	if settings.TagFilter != nil && *settings.TagFilter != "" && link != nil {
		tags, err := s.postgres.GetLinkTags(link.ID)
		if err != nil {
			s.logger.Error("Failed to get link tags: %v", err)
			// Continue without tag check on error
		} else {
			hasTag := false
			for _, tag := range tags {
				if tag == *settings.TagFilter {
					hasTag = true
					break
				}
			}
			if !hasTag {
				s.logger.Debug("Link doesn't have tag filter %s, skipping", *settings.TagFilter)
				return nil
			}
		}
	}

	// Check quiet hours
	if s.postgres.IsInQuietHours(settings) {
		s.logger.Debug("User %d is in quiet hours, skipping notification", event.UserID)
		return nil
	}

	// Format and send message
	text, keyboard := s.formatEventMessage(event, link)
	return s.sendNotification(event.UserID, text, keyboard)
}

// formatEventMessage returns formatted message text and optional inline keyboard
func (s *Service) formatEventMessage(event *storage.UserEvent, link *storage.Link) (string, *tgbotapi.InlineKeyboardMarkup) {
	var shortCode string
	if link != nil {
		shortCode = link.ShortCode
	} else if event.ShortCode != "" {
		shortCode = event.ShortCode
	}

	shortURL := s.baseURL + "/" + shortCode

	switch event.EventType {
	case storage.EventTypeSpike:
		multiplier := 10
		if data, ok := event.Data["multiplier"].(float64); ok {
			multiplier = int(data)
		}
		text := fmt.Sprintf("🚀 <b>Всплеск трафика!</b>\n\nСсылка <code>%s</code> получает в %dx больше кликов чем обычно!", shortCode, multiplier)

		keyboard := tgbotapi.NewInlineKeyboardMarkup(
			tgbotapi.NewInlineKeyboardRow(
				tgbotapi.NewInlineKeyboardButtonURL("📊 Источники", s.baseURL+"/webapp#link/"+shortCode),
				tgbotapi.NewInlineKeyboardButtonData("📤 Экспорт", "export_"+shortCode),
			),
		)
		return text, &keyboard

	case storage.EventTypeMilestone:
		clicks := 0
		if data, ok := event.Data["clicks"].(float64); ok {
			clicks = int(data)
		}
		text := fmt.Sprintf("🎯 <b>Milestone!</b>\n\nСсылка <code>%s</code> достигла <b>%d кликов</b>!", shortCode, clicks)

		keyboard := tgbotapi.NewInlineKeyboardMarkup(
			tgbotapi.NewInlineKeyboardRow(
				tgbotapi.NewInlineKeyboardButtonURL("📊 Статистика", s.baseURL+"/webapp#link/"+shortCode),
				tgbotapi.NewInlineKeyboardButtonSwitch("📤 Поделиться", shortURL),
			),
		)
		return text, &keyboard

	case storage.EventTypeSecurity:
		reason := "нарушение правил"
		if data, ok := event.Data["reason"].(string); ok && data != "" {
			reason = data
		}
		text := fmt.Sprintf("🛡️ <b>Безопасность</b>\n\nСсылка <code>%s</code> была заблокирована.\n\nПричина: %s", shortCode, reason)

		keyboard := tgbotapi.NewInlineKeyboardMarkup(
			tgbotapi.NewInlineKeyboardRow(
				tgbotapi.NewInlineKeyboardButtonData("❓ Причина", "reason_"+shortCode),
				tgbotapi.NewInlineKeyboardButtonData("📝 Апелляция", "appeal_"+shortCode),
			),
		)
		return text, &keyboard

	case storage.EventTypeExpiring:
		hoursLeft := 24
		if data, ok := event.Data["hours_left"].(float64); ok {
			hoursLeft = int(data)
		}
		text := fmt.Sprintf("⏰ <b>Истекает ссылка</b>\n\nСсылка <code>%s</code> истекает через <b>%d ч.</b>\n\nПродлите или обновите до Premium!", shortCode, hoursLeft)

		keyboard := tgbotapi.NewInlineKeyboardMarkup(
			tgbotapi.NewInlineKeyboardRow(
				tgbotapi.NewInlineKeyboardButtonData("🔄 Продлить", "extend_"+shortCode),
				tgbotapi.NewInlineKeyboardButtonData("🗑 Удалить", "delete_"+shortCode),
			),
			tgbotapi.NewInlineKeyboardRow(
				tgbotapi.NewInlineKeyboardButtonData("💎 Premium", "upgrade_premium"),
			),
		)
		return text, &keyboard

	case storage.EventTypeFirstClick:
		text := fmt.Sprintf("🎉 <b>Первый клик!</b>\n\nСсылка <code>%s</code> получила первый клик!", shortCode)

		keyboard := tgbotapi.NewInlineKeyboardMarkup(
			tgbotapi.NewInlineKeyboardRow(
				tgbotapi.NewInlineKeyboardButtonURL("📊 Статистика", s.baseURL+"/webapp#link/"+shortCode),
			),
		)
		return text, &keyboard

	case storage.EventTypeGeoNew:
		country := "Unknown"
		if data, ok := event.Data["country"].(string); ok {
			country = data
		}
		text := fmt.Sprintf("🌍 <b>Новая география</b>\n\nСсылка <code>%s</code> получила клик из <b>%s</b>!", shortCode, country)

		keyboard := tgbotapi.NewInlineKeyboardMarkup(
			tgbotapi.NewInlineKeyboardRow(
				tgbotapi.NewInlineKeyboardButtonURL("📊 География", s.baseURL+"/webapp#link/"+shortCode),
			),
		)
		return text, &keyboard

	case storage.EventTypeRefNew:
		referrer := "unknown"
		if data, ok := event.Data["referrer"].(string); ok {
			referrer = data
		}
		text := fmt.Sprintf("🔗 <b>Новый источник</b>\n\nСсылка <code>%s</code> получила трафик от <b>%s</b>!", shortCode, referrer)

		keyboard := tgbotapi.NewInlineKeyboardMarkup(
			tgbotapi.NewInlineKeyboardRow(
				tgbotapi.NewInlineKeyboardButtonURL("📊 Источники", s.baseURL+"/webapp#link/"+shortCode),
			),
		)
		return text, &keyboard

	default:
		// Generic event notification
		text := fmt.Sprintf("📋 <b>%s</b>\n\n%s", event.EventType, event.Title)
		return text, nil
	}
}

// sendNotification sends the formatted notification to user
func (s *Service) sendNotification(userID int64, text string, keyboard *tgbotapi.InlineKeyboardMarkup) error {
	msg := tgbotapi.NewMessage(userID, text)
	msg.ParseMode = "HTML"
	if keyboard != nil {
		msg.ReplyMarkup = keyboard
	}

	_, err := s.bot.Send(msg)
	if err != nil {
		s.logger.Error("Failed to send notification to user %d: %v", userID, err)
		return err
	}

	s.logger.Info("Sent notification to user %d", userID)
	return nil
}

// SendDirectNotification sends a direct notification without event checking
// Used for system messages or test notifications
func (s *Service) SendDirectNotification(userID int64, text string) error {
	if s.bot == nil {
		return fmt.Errorf("bot not configured")
	}

	msg := tgbotapi.NewMessage(userID, text)
	msg.ParseMode = "HTML"

	_, err := s.bot.Send(msg)
	return err
}
