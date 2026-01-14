package bot

import (
	"fmt"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	qrcode "github.com/skip2/go-qrcode"
	"redirectpro/internal/config"
	"redirectpro/internal/links"
	"redirectpro/internal/storage"
	"redirectpro/pkg/logger"
)

// Bot represents Telegram bot
type Bot struct {
	api           *tgbotapi.BotAPI
	postgres      *storage.PostgresDB
	redis         *storage.RedisClient
	config        *config.Config
	logger        *logger.Logger
	handlers      *Handlers
	rateLimiter   *RateLimiter
	conversations *ConversationManager
	linkService   *links.Service
}

// SetLinkService sets the link service for unified link operations
func (b *Bot) SetLinkService(svc *links.Service) {
	b.linkService = svc
}

// New creates a new bot instance
func New(cfg *config.Config, postgres *storage.PostgresDB, redis *storage.RedisClient) (*Bot, error) {
	api, err := tgbotapi.NewBotAPI(cfg.TelegramBotToken)
	if err != nil {
		return nil, fmt.Errorf("failed to create bot: %w", err)
	}

	log := logger.New("bot")
	api.Debug = cfg.IsDevelopment()

	bot := &Bot{
		api:           api,
		postgres:      postgres,
		redis:         redis,
		config:        cfg,
		logger:        log,
		rateLimiter:   NewRateLimiter(2 * time.Second), // 2 seconds between requests per user
		conversations: NewConversationManager(),
	}

	// Initialize handlers
	bot.handlers = NewHandlers(bot)

	log.Info("Bot authorized as @%s", api.Self.UserName)
	return bot, nil
}

// Start starts the bot
func (b *Bot) Start() error {
	b.logger.Info("Starting bot...")

	// Set Menu Button (WebApp button near chat input)
	b.SetMenuButton()

	// Set bot commands
	b.SetCommands()

	// Start subscription renewal reminder job (every 6 hours)
	go b.startSubscriptionReminderJob()

	// Start subscription degradation job (every hour)
	go b.startSubscriptionDegradationJob()

	u := tgbotapi.NewUpdate(0)
	u.Timeout = 60

	updates := b.api.GetUpdatesChan(u)

	for update := range updates {
		// Handle PreCheckoutQuery (Telegram Stars payment validation)
		if update.PreCheckoutQuery != nil {
			go b.handlers.HandlePreCheckoutQuery(update.PreCheckoutQuery)
			continue
		}

		if update.Message != nil {
			// Handle SuccessfulPayment (Telegram Stars payment completion)
			if update.Message.SuccessfulPayment != nil {
				go b.handlers.HandleSuccessfulPayment(update.Message)
				continue
			}

			// Process regular message in goroutine
			go b.handleMessage(update.Message)
		} else if update.CallbackQuery != nil {
			// Process callback query (inline button clicks)
			go b.handleCallbackQuery(update.CallbackQuery)
		}
	}

	return nil
}

// SetMenuButton sets the WebApp button next to chat input field
func (b *Bot) SetMenuButton() {
	webAppURL := b.config.GetBaseURL() + "/webapp"

	// Use raw API call for setChatMenuButton (not in tgbotapi v5)
	params := tgbotapi.Params{}
	params.AddNonEmpty("menu_button", fmt.Sprintf(
		`{"type":"web_app","text":"📊 Статистика","web_app":{"url":"%s"}}`,
		webAppURL,
	))

	_, err := b.api.MakeRequest("setChatMenuButton", params)
	if err != nil {
		b.logger.Error("Failed to set menu button: %v", err)
	} else {
		b.logger.Info("Menu button set: WebApp → %s", webAppURL)
	}
}

// SetCommands sets the bot commands list shown in Telegram menu
func (b *Bot) SetCommands() {
	commands := []tgbotapi.BotCommand{
		{Command: "start", Description: "Начать работу"},
		{Command: "help", Description: "Справка по командам"},
		{Command: "mylinks", Description: "Мои ссылки"},
		{Command: "mystats", Description: "Моя статистика"},
		{Command: "smartlink", Description: "Создать Smart-ссылку"},
		{Command: "pay", Description: "Premium подписка"},
	}

	cfg := tgbotapi.NewSetMyCommands(commands...)
	_, err := b.api.Request(cfg)
	if err != nil {
		b.logger.Error("Failed to set commands: %v", err)
	} else {
		b.logger.Info("Bot commands set (%d commands)", len(commands))
	}
}

// handleMessage routes messages to appropriate handlers
func (b *Bot) handleMessage(message *tgbotapi.Message) {
	// Log incoming message
	b.logger.Info("Message from @%s (ID: %d): %s", message.From.UserName, message.From.ID, message.Text)

	// Rate limiting check
	if !b.rateLimiter.Check(message.From.ID) {
		b.logger.Warn("Rate limit exceeded for user %d (@%s)", message.From.ID, message.From.UserName)
		msg := tgbotapi.NewMessage(message.Chat.ID, "⚠️ Слишком много запросов. Пожалуйста, подождите немного.")
		b.api.Send(msg)
		return
	}

	// Create or update user in database
	user := &storage.User{
		TelegramID:       message.From.ID,
		Username:         message.From.UserName,
		SubscriptionType: "free",
	}
	_ = b.postgres.CreateUser(user)

	// Check if user is in an active conversation (e.g., SmartLink builder)
	if state := b.conversations.GetState(message.From.ID); state != nil && IsSmartLinkStep(state.Step) {
		b.handlers.HandleSmartLinkTextInput(message, state)
		return
	}

	// Handle commands
	if message.IsCommand() {
		b.handleCommand(message)
		return
	}

	// Handle Reply Keyboard buttons
	if b.isButtonText(message.Text) {
		b.handleButton(message)
		return
	}

	// Auto-shorten URLs (if message contains http/https)
	if b.containsURL(message.Text) {
		b.handlers.HandleURL(message)
		return
	}

	// Default response - show hint
	b.SendMessage(message.Chat.ID, "Отправь мне ссылку, и я её сокращу!")
}

// handleCommand routes commands to handlers
func (b *Bot) handleCommand(message *tgbotapi.Message) {
	switch message.Command() {
	case "start":
		b.handlers.HandleStart(message)
	case "help":
		b.handlers.HandleHelp(message)
	case "shorten":
		b.handlers.HandleShorten(message)
	case "mylinks":
		b.handlers.HandleMyLinks(message)
	case "stats":
		b.handlers.HandleStats(message)
	case "mystats":
		b.handlers.HandleMyStats(message)
	case "subscribe":
		b.handlers.HandleSubscribe(message)
	case "smartlink":
		b.handlers.HandleSmartLink(message)
	case "pay":
		b.handlers.HandlePay(message)
	case "report":
		b.handlers.HandleReport(message)
	default:
		b.SendMessage(message.Chat.ID, "Неизвестная команда. Используйте /help для справки.")
	}
}

// SendMessage sends a text message
func (b *Bot) SendMessage(chatID int64, text string) error {
	b.logger.Info("Sending message to chat %d: %s", chatID, text[:min(len(text), 50)])
	msg := tgbotapi.NewMessage(chatID, text)
	msg.ParseMode = "HTML"
	_, err := b.api.Send(msg)
	if err != nil {
		b.logger.Error("Failed to send message: %v", err)
	}
	return err
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// SendMessageMarkdown sends a message with markdown
func (b *Bot) SendMessageMarkdown(chatID int64, text string) error {
	msg := tgbotapi.NewMessage(chatID, text)
	msg.ParseMode = "Markdown"
	_, err := b.api.Send(msg)
	return err
}

// EditMessage edits a text message
func (b *Bot) EditMessage(chatID int64, messageID int, newText string) error {
	msg := tgbotapi.NewEditMessageText(chatID, messageID, newText)
	msg.ParseMode = "HTML"
	_, err := b.api.Send(msg)
	if err != nil {
		b.logger.Error("Failed to edit message: %v", err)
	}
	return err
}

// EditMessageWithKeyboard edits a message with inline keyboard
func (b *Bot) EditMessageWithKeyboard(chatID int64, messageID int,
	newText string, keyboard tgbotapi.InlineKeyboardMarkup) error {
	msg := tgbotapi.NewEditMessageText(chatID, messageID, newText)
	msg.ReplyMarkup = &keyboard
	msg.ParseMode = "HTML"
	_, err := b.api.Send(msg)
	if err != nil {
		b.logger.Error("Failed to edit message with keyboard: %v", err)
	}
	return err
}

// DeleteMessage deletes a message
func (b *Bot) DeleteMessage(chatID int64, messageID int) error {
	msg := tgbotapi.NewDeleteMessage(chatID, messageID)
	_, err := b.api.Send(msg)
	return err
}

// containsURL checks if text contains a URL or looks like a domain
func (b *Bot) containsURL(text string) bool {
	text = strings.TrimSpace(text)

	// Check for http:// or https:// prefix
	if strings.HasPrefix(text, "http://") || strings.HasPrefix(text, "https://") {
		return true
	}

	// Check if it looks like a domain (contains dot and no spaces)
	if strings.Contains(text, ".") && !strings.Contains(text, " ") {
		// Basic check: has at least one dot and looks like domain
		// e.g., "google.com", "example.org", "github.com/user/repo"
		parts := strings.Split(text, "/")
		domain := parts[0]

		// Domain should have at least one dot and valid characters
		if strings.Contains(domain, ".") && len(domain) > 3 {
			return true
		}
	}

	return false
}

// isButtonText checks if text matches a keyboard button
func (b *Bot) isButtonText(text string) bool {
	buttons := []string{
		"🔗 Создать ссылку",
		"📊 Моя статистика",
		"💎 Premium за 19₽",
		"❓ Помощь",
	}
	for _, btn := range buttons {
		if text == btn {
			return true
		}
	}
	return false
}

// handleButton handles keyboard button clicks
func (b *Bot) handleButton(message *tgbotapi.Message) {
	switch message.Text {
	case "🔗 Создать ссылку":
		b.SendMessage(message.Chat.ID, "Отправь мне ссылку, которую нужно сократить")
	case "📊 Моя статистика":
		b.handlers.HandleMyStats(message)
	case "💎 Premium за 19₽":
		b.handlers.HandlePay(message)
	case "❓ Помощь":
		b.handlers.HandleHelp(message)
	}
}

// handleCallbackQuery handles inline button callbacks
func (b *Bot) handleCallbackQuery(callback *tgbotapi.CallbackQuery) {
	// Log incoming callback
	b.logger.Info("Callback from @%s (ID: %d): %s", callback.From.UserName, callback.From.ID, callback.Data)

	// Send immediate response to remove "loading" indicator
	callbackConfig := tgbotapi.NewCallback(callback.ID, "")
	b.api.Send(callbackConfig)

	// Route to handlers
	b.handlers.HandleCallback(callback)
}

// Stop stops the bot
func (b *Bot) Stop() {
	b.api.StopReceivingUpdates()
	b.logger.Info("Bot stopped")
}

// GenerateQRCode generates a QR code PNG for the given URL
func (b *Bot) GenerateQRCode(url string) ([]byte, error) {
	return qrcode.Encode(url, qrcode.Medium, 256)
}

// startSubscriptionReminderJob runs a background job to remind users about expiring subscriptions
func (b *Bot) startSubscriptionReminderJob() {
	b.logger.Info("Subscription reminder job started (runs every 6 hours)")

	// Run immediately on start
	b.sendSubscriptionReminders()

	ticker := time.NewTicker(6 * time.Hour)
	defer ticker.Stop()

	for range ticker.C {
		b.sendSubscriptionReminders()
	}
}

// sendSubscriptionReminders sends renewal reminders to users with expiring subscriptions
func (b *Bot) sendSubscriptionReminders() {
	// Get users whose subscription expires within 3 days
	users, err := b.postgres.GetExpiringSubscriptions(3)
	if err != nil {
		b.logger.Error("Failed to get expiring subscriptions: %v", err)
		return
	}

	if len(users) == 0 {
		return
	}

	b.logger.Info("Found %d users with expiring subscriptions", len(users))

	for _, user := range users {
		daysLeft := int(time.Until(*user.SubscriptionUntil).Hours() / 24)
		if daysLeft < 0 {
			daysLeft = 0
		}

		// Build renewal message
		var daysText string
		switch daysLeft {
		case 0:
			daysText = "сегодня"
		case 1:
			daysText = "завтра"
		case 2:
			daysText = "через 2 дня"
		case 3:
			daysText = "через 3 дня"
		default:
			daysText = fmt.Sprintf("через %d дней", daysLeft)
		}

		text := fmt.Sprintf(
			"⏰ *Напоминание о подписке*\n\n"+
				"Ваша Premium подписка истекает %s (%s).\n\n"+
				"Продлите сейчас, чтобы сохранить:\n"+
				"• Безлимитные ссылки\n"+
				"• Smart Links\n"+
				"• Без рекламы\n"+
				"• Вечные ссылки",
			daysText,
			user.SubscriptionUntil.Format("02.01.2006"),
		)

		// Create inline keyboard with renewal buttons
		keyboard := tgbotapi.NewInlineKeyboardMarkup(
			tgbotapi.NewInlineKeyboardRow(
				tgbotapi.NewInlineKeyboardButtonData(fmt.Sprintf("⭐ %d Stars — Месяц", b.config.StarsMonthly), "pay_monthly"),
				tgbotapi.NewInlineKeyboardButtonData(fmt.Sprintf("⭐ %d Stars — Год", b.config.StarsYearly), "pay_yearly"),
			),
		)

		msg := tgbotapi.NewMessage(user.TelegramID, text)
		msg.ParseMode = "Markdown"
		msg.ReplyMarkup = keyboard

		_, err := b.api.Send(msg)
		if err != nil {
			b.logger.Error("Failed to send renewal reminder to user %d: %v", user.TelegramID, err)
			continue
		}

		// Mark reminder as sent (to avoid sending again within 7 days)
		_ = b.postgres.MarkSubscriptionReminderSent(user.TelegramID)

		b.logger.Info("Sent renewal reminder to user %d (@%s)", user.TelegramID, user.Username)

		// Small delay to avoid rate limiting
		time.Sleep(100 * time.Millisecond)
	}
}

// startSubscriptionDegradationJob runs hourly to downgrade expired subscriptions
func (b *Bot) startSubscriptionDegradationJob() {
	b.logger.Info("Subscription degradation job started (runs every hour)")

	// Run immediately on start
	b.degradeExpiredSubscriptions()

	ticker := time.NewTicker(1 * time.Hour)
	defer ticker.Stop()

	for range ticker.C {
		b.degradeExpiredSubscriptions()
	}
}

// degradeExpiredSubscriptions downgrades users with expired premium to free tier
func (b *Bot) degradeExpiredSubscriptions() {
	users, err := b.postgres.GetExpiredPremiumUsers()
	if err != nil {
		b.logger.Error("Failed to get expired premium users: %v", err)
		return
	}

	if len(users) == 0 {
		return
	}

	b.logger.Info("Found %d users with expired subscriptions to degrade", len(users))

	for _, user := range users {
		// Degrade: set subscription_type=free, set 48h expiry on links, block links over limit
		err := b.postgres.DegradeExpiredSubscription(user.TelegramID, b.config.FreeTierLinks)
		if err != nil {
			b.logger.Error("Failed to degrade user %d: %v", user.TelegramID, err)
			continue
		}

		// Notify user about downgrade
		text := "⚠️ <b>Ваша Premium подписка истекла</b>\n\n" +
			"• Ваши ссылки теперь живут 48 часов\n" +
			"• Лимит: 5 активных ссылок\n" +
			"• Ссылки сверх лимита деактивированы\n\n" +
			"Продлите подписку: /pay"

		msg := tgbotapi.NewMessage(user.TelegramID, text)
		msg.ParseMode = "HTML"

		// Add renewal buttons
		keyboard := tgbotapi.NewInlineKeyboardMarkup(
			tgbotapi.NewInlineKeyboardRow(
				tgbotapi.NewInlineKeyboardButtonData(fmt.Sprintf("⭐ %d Stars — Месяц", b.config.StarsMonthly), "pay_monthly"),
				tgbotapi.NewInlineKeyboardButtonData(fmt.Sprintf("⭐ %d Stars — Год", b.config.StarsYearly), "pay_yearly"),
			),
		)
		msg.ReplyMarkup = keyboard

		_, err = b.api.Send(msg)
		if err != nil {
			b.logger.Error("Failed to send degradation notice to user %d: %v", user.TelegramID, err)
		}

		b.logger.Info("Degraded user %d (@%s) to free tier", user.TelegramID, user.Username)

		// Small delay to avoid rate limiting
		time.Sleep(100 * time.Millisecond)
	}
}
