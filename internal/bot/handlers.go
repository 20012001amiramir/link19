package bot

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"redirectpro/internal/storage"
)

// APIResponse matches the unified JSON format from response package
type APIResponse struct {
	Success bool            `json:"success"`
	Data    json.RawMessage `json:"data,omitempty"`
	Error   *APIError       `json:"error,omitempty"`
}

// APIError represents error info in API response
type APIError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Handlers holds all command handlers
type Handlers struct {
	bot *Bot
}

// NewHandlers creates new handlers
func NewHandlers(bot *Bot) *Handlers {
	return &Handlers{bot: bot}
}

// HandleStart handles /start command
func (h *Handlers) HandleStart(message *tgbotapi.Message) {
	// Ensure user exists in database (CreateUser uses upsert)
	user := &storage.User{
		TelegramID:       message.From.ID,
		Username:         message.From.UserName,
		SubscriptionType: "free",
	}
	h.bot.postgres.CreateUser(user)

	// Check for deep link arguments (pay_monthly, pay_yearly, subscribe)
	args := message.CommandArguments()
	switch args {
	case "pay_monthly":
		h.sendPaymentInvoice(message.Chat.ID, "monthly")
		return
	case "pay_yearly":
		h.sendPaymentInvoice(message.Chat.ID, "yearly")
		return
	case "subscribe":
		h.HandleSubscribe(message)
		return
	}

	// Try to grant 7-day trial for new users (atomic - only works if trial_used_at is NULL)
	trialGranted, _ := h.bot.postgres.GrantTrialSubscription(message.From.ID)
	if trialGranted {
		// NEW USER - got trial! Show special welcome
		h.sendTrialWelcome(message)
		return
	}

	// Check if user has any links (returning user gets stats, new user gets short welcome)
	stats, _ := h.bot.postgres.GetUserStats(message.From.ID)

	if stats != nil && stats.TotalLinks > 0 {
		// Returning user - show stats
		user, _ := h.bot.postgres.GetUser(message.From.ID)
		welcomeText := FormatWelcome(user, stats.TotalLinks, stats.TotalClicks)
		msg := tgbotapi.NewMessage(message.Chat.ID, welcomeText)
		msg.ReplyMarkup = GetMainKeyboard()
		msg.ParseMode = "HTML"
		h.bot.api.Send(msg)
	} else {
		// User who already used trial but has no links - show regular welcome
		msg := tgbotapi.NewMessage(message.Chat.ID, MsgWelcomeShort)
		msg.ReplyMarkup = GetStartKeyboard()
		msg.ParseMode = "HTML"
		h.bot.api.Send(msg)

		// Also show the main keyboard in a follow-up
		keyboardMsg := tgbotapi.NewMessage(message.Chat.ID, "⬇️")
		keyboardMsg.ReplyMarkup = GetMainKeyboard()
		h.bot.api.Send(keyboardMsg)
	}
}

// sendTrialWelcome sends welcome message for new users who got 7-day trial
func (h *Handlers) sendTrialWelcome(message *tgbotapi.Message) {
	until := time.Now().Add(7 * 24 * time.Hour)

	text := fmt.Sprintf(
		"🎉 <b>Добро пожаловать в Link19!</b>\n\n"+
			"Вам активирован <b>7 дней Premium</b> бесплатно!\n"+
			"Действует до: %s\n\n"+
			"✨ <b>Что доступно:</b>\n"+
			"• Безлимитные ссылки\n"+
			"• Smart Links (iOS/Android)\n"+
			"• UTM аналитика\n"+
			"• Ссылки без срока жизни\n"+
			"• Без рекламы\n\n"+
			"Отправьте любую ссылку — и я её сокращу!",
		until.Format("02.01.2006"),
	)

	msg := tgbotapi.NewMessage(message.Chat.ID, text)
	msg.ParseMode = "HTML"
	msg.ReplyMarkup = GetMainKeyboard()
	h.bot.api.Send(msg)

	h.bot.logger.Info("Trial granted to user %d (@%s) until %s",
		message.From.ID, message.From.UserName, until.Format("2006-01-02"))
}

// HandleHelp handles /help command
func (h *Handlers) HandleHelp(message *tgbotapi.Message) {
	msg := tgbotapi.NewMessage(message.Chat.ID, MsgHelp)
	msg.ParseMode = "HTML"
	h.bot.api.Send(msg)
}

// HandleShorten handles /shorten command
func (h *Handlers) HandleShorten(message *tgbotapi.Message) {
	// Check if user is blocked
	if blocked, msg := h.isUserBlocked(message.From.ID); blocked {
		h.bot.SendMessage(message.Chat.ID, msg)
		return
	}

	args := message.CommandArguments()
	if args == "" {
		h.bot.SendMessage(message.Chat.ID, "Использование: /shorten <url>\n\nПример: /shorten https://example.com")
		return
	}

	// Send checking message
	checkingMsg := tgbotapi.NewMessage(message.Chat.ID, "🔍 Проверяю ссылку на безопасность...")
	checkingMsg.ParseMode = "HTML"
	sent, err := h.bot.api.Send(checkingMsg)
	if err != nil {
		h.bot.logger.Error("Failed to send checking message: %v", err)
		return
	}

	h.createShortLink(message.Chat.ID, message.From.ID, args, nil, sent.MessageID)
}

// HandleURL handles plain URL messages
func (h *Handlers) HandleURL(message *tgbotapi.Message) {
	// Check if user is blocked
	if blocked, msg := h.isUserBlocked(message.From.ID); blocked {
		h.bot.SendMessage(message.Chat.ID, msg)
		return
	}

	url := strings.TrimSpace(message.Text)

	// Send checking message
	checkingMsg := tgbotapi.NewMessage(message.Chat.ID, "🔍 Проверяю ссылку на безопасность...")
	checkingMsg.ParseMode = "HTML"
	sent, err := h.bot.api.Send(checkingMsg)
	if err != nil {
		h.bot.logger.Error("Failed to send checking message: %v", err)
		return
	}

	// Pass messageID for editing (API will normalize and validate)
	h.createShortLink(message.Chat.ID, message.From.ID, url, nil, sent.MessageID)
}

// HandleMyLinks handles /mylinks command
func (h *Handlers) HandleMyLinks(message *tgbotapi.Message) {
	links, err := h.bot.postgres.GetUserLinks(message.From.ID, 20, 0)
	if err != nil {
		h.bot.SendMessage(message.Chat.ID, "Ошибка при получении ссылок")
		return
	}

	if len(links) == 0 {
		h.bot.SendMessage(message.Chat.ID, MsgNoLinks)
		return
	}

	// Send header message
	headerMsg := fmt.Sprintf("📋 Ваши ссылки (%d):\n", len(links))
	h.bot.SendMessage(message.Chat.ID, headerMsg)

	// Send each link as separate message with inline buttons
	for i, link := range links {
		shortURL := fmt.Sprintf("%s/%s", h.bot.config.GetBaseURL(), link.ShortCode)
		clicks, _ := h.bot.redis.GetClickCount(link.ShortCode)

		// Truncate long URL
		displayURL := link.LongURL
		if len(link.LongURL) > 60 {
			displayURL = link.LongURL[:57] + "..."
		}

		// Get link status (blocked/expired/expiring)
		status := FormatLinkStatus(link)
		text := fmt.Sprintf("🔗 %s\n📊 %s\n👆 %d переходов\n%s", shortURL, displayURL, clicks, status)

		// Determine link state for context-aware keyboard
		isExpiring := false
		isExpired := link.IsExpired()
		isBlocked := link.IsBlocked
		if link.ExpiresAt != nil && !isExpired {
			remaining := link.TimeUntilExpiry()
			isExpiring = remaining < 6*time.Hour && remaining > 0
		}

		msg := tgbotapi.NewMessage(message.Chat.ID, text)
		msg.ReplyMarkup = GetLinkManagementKeyboardWithState(link.ShortCode, isExpiring, isExpired, isBlocked)
		msg.ParseMode = "HTML"
		h.bot.api.Send(msg)

		// Delay to avoid Telegram flood limits
		if i < len(links)-1 {
			time.Sleep(50 * time.Millisecond)
		}
	}
}

// HandleStats handles /stats command
func (h *Handlers) HandleStats(message *tgbotapi.Message) {
	args := message.CommandArguments()
	if args == "" {
		h.bot.SendMessage(message.Chat.ID, "Использование: /stats [код]\n\nПример: /stats abc123")
		return
	}

	stats, err := h.bot.postgres.GetLinkStats(args)
	if err != nil {
		h.bot.SendMessage(message.Chat.ID, "Ошибка при получении статистики")
		return
	}

	if stats == nil {
		h.bot.SendMessage(message.Chat.ID, MsgLinkNotFound)
		return
	}

	// Format clicks by date
	var clicksByDate []string
	for i, cbd := range stats.ClicksByDate {
		if i >= 7 {
			break
		}
		clicksByDate = append(clicksByDate, fmt.Sprintf("  %s: %d", cbd.Date.Format("02.01"), cbd.Count))
	}

	msg := FormatStats(stats.ShortCode, stats.LongURL, stats.TotalClicks, clicksByDate)
	h.bot.SendMessage(message.Chat.ID, msg)
}

// HandleMyStats handles /mystats command
func (h *Handlers) HandleMyStats(message *tgbotapi.Message) {
	stats, err := h.bot.postgres.GetUserStats(message.From.ID)
	if err != nil {
		h.bot.SendMessage(message.Chat.ID, "Ошибка при получении статистики")
		return
	}

	text := FormatMyStats(stats.TotalLinks, stats.TotalClicks)

	// Add WebApp button for detailed stats
	webAppURL := h.bot.config.GetBaseURL() + "/webapp"
	keyboard := GetMyStatsKeyboard(webAppURL)

	msg := tgbotapi.NewMessage(message.Chat.ID, text)
	msg.ParseMode = "HTML"
	msg.ReplyMarkup = keyboard
	h.bot.api.Send(msg)
}

// HandleSubscribe handles /subscribe command
func (h *Handlers) HandleSubscribe(message *tgbotapi.Message) {
	user, err := h.bot.postgres.GetUser(message.From.ID)
	if err != nil {
		h.bot.SendMessage(message.Chat.ID, "Ошибка при получении данных пользователя")
		return
	}

	if user != nil && user.IsSubscribed() {
		// Check for lifetime premium (year > 2090 or subscription_type == "lifetime")
		if user.SubscriptionUntil.Year() > 2090 || user.SubscriptionType == "lifetime" {
			h.bot.SendMessage(message.Chat.ID, MsgSubscriptionLifetime)
			return
		}
		msg := FormatSubscriptionActive(*user.SubscriptionUntil)
		h.bot.SendMessage(message.Chat.ID, msg)
		return
	}

	// Free tier
	linkCount, _ := h.bot.postgres.CountUserLinks(message.From.ID)
	msg := FormatSubscriptionFree(linkCount, h.bot.config.FreeTierLinks)
	h.bot.SendMessage(message.Chat.ID, msg)
}

// HandleSmartLink handles /smartlink command
func (h *Handlers) HandleSmartLink(message *tgbotapi.Message) {
	// Check if user is blocked
	if blocked, msg := h.isUserBlocked(message.From.ID); blocked {
		h.bot.SendMessage(message.Chat.ID, msg)
		return
	}

	args := message.CommandArguments()
	parts := strings.Fields(args)

	// If no arguments, start interactive builder
	if len(parts) == 0 {
		h.startSmartLinkBuilder(message)
		return
	}

	// Legacy mode: all 3 URLs in one command
	if len(parts) < 3 {
		h.bot.SendMessage(message.Chat.ID, `Использование: /smartlink <ios_url> <android_url> <default_url>

Или просто /smartlink для интерактивного режима`)
		return
	}

	// Check subscription
	user, _ := h.bot.postgres.GetUser(message.From.ID)
	if user == nil || !user.IsSubscribed() {
		h.bot.SendMessage(message.Chat.ID, "Smart Links доступны только для Premium подписчиков.\n\nПерейти на Premium: /subscribe")
		return
	}

	config := &storage.SmartLinkConfig{
		IOSUrl:     parts[0],
		AndroidUrl: parts[1],
		DefaultUrl: parts[2],
	}

	// Send checking message
	checkingMsg := tgbotapi.NewMessage(message.Chat.ID, "🔍 Проверяю ссылку на безопасность...")
	checkingMsg.ParseMode = "HTML"
	sent, err := h.bot.api.Send(checkingMsg)
	if err != nil {
		h.bot.logger.Error("Failed to send checking message: %v", err)
		return
	}

	h.createShortLink(message.Chat.ID, message.From.ID, parts[2], config, sent.MessageID)
}

// ============== SmartLink Builder Handlers ==============

// startSmartLinkBuilder initiates the interactive SmartLink builder
func (h *Handlers) startSmartLinkBuilder(message *tgbotapi.Message) {
	// Check subscription
	user, _ := h.bot.postgres.GetUser(message.From.ID)
	if user == nil || !user.IsSubscribed() {
		msg := tgbotapi.NewMessage(message.Chat.ID, MsgSmartLinkPremiumRequired)
		msg.ParseMode = "HTML"
		msg.ReplyMarkup = GetUpgradeKeyboard()
		h.bot.api.Send(msg)
		return
	}

	// Start conversation
	state := &ConversationState{
		Step:      StepSmartLinkIOS,
		Data:      make(map[string]string),
		StartedAt: time.Now(),
	}
	h.bot.conversations.SetState(message.From.ID, state)

	// Send first step message
	msg := tgbotapi.NewMessage(message.Chat.ID, MsgSmartLinkStart)
	msg.ParseMode = "HTML"
	msg.ReplyMarkup = GetSmartLinkIOSKeyboard()
	sent, _ := h.bot.api.Send(msg)

	// Store message ID for potential editing
	state.MessageID = sent.MessageID
	h.bot.conversations.SetState(message.From.ID, state)
}

// HandleSmartLinkTextInput processes text input during SmartLink flow
func (h *Handlers) HandleSmartLinkTextInput(message *tgbotapi.Message, state *ConversationState) {
	url := strings.TrimSpace(message.Text)

	// Basic URL validation
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		h.bot.SendMessage(message.Chat.ID, "Введите корректную ссылку (начиная с http:// или https://)")
		return
	}

	chatID := message.Chat.ID
	userID := message.From.ID

	switch state.Step {
	case StepSmartLinkIOS:
		state.Data[KeyIOSUrl] = url
		h.advanceToAndroidStep(chatID, userID, state)

	case StepSmartLinkAndroid:
		state.Data[KeyAndroidUrl] = url
		h.advanceToDefaultStep(chatID, userID, state)

	case StepSmartLinkDefault:
		state.Data[KeyDefaultUrl] = url
		h.showSmartLinkPreview(chatID, userID, state)
	}
}

// advanceToAndroidStep moves to Android URL collection
func (h *Handlers) advanceToAndroidStep(chatID, userID int64, state *ConversationState) {
	state.Step = StepSmartLinkAndroid
	h.bot.conversations.SetState(userID, state)

	text := FormatSmartLinkAndroid(state.Data[KeyIOSUrl])
	msg := tgbotapi.NewMessage(chatID, text)
	msg.ParseMode = "HTML"
	msg.ReplyMarkup = GetSmartLinkAndroidKeyboard()
	sent, _ := h.bot.api.Send(msg)
	state.MessageID = sent.MessageID
	h.bot.conversations.SetState(userID, state)
}

// advanceToDefaultStep moves to default URL collection
func (h *Handlers) advanceToDefaultStep(chatID, userID int64, state *ConversationState) {
	state.Step = StepSmartLinkDefault
	h.bot.conversations.SetState(userID, state)

	text := FormatSmartLinkDefault(state.Data[KeyIOSUrl], state.Data[KeyAndroidUrl])
	msg := tgbotapi.NewMessage(chatID, text)
	msg.ParseMode = "HTML"
	msg.ReplyMarkup = GetSmartLinkDefaultKeyboard()
	sent, _ := h.bot.api.Send(msg)
	state.MessageID = sent.MessageID
	h.bot.conversations.SetState(userID, state)
}

// showSmartLinkPreview displays the confirmation preview
func (h *Handlers) showSmartLinkPreview(chatID, userID int64, state *ConversationState) {
	state.Step = StepSmartLinkConfirm
	h.bot.conversations.SetState(userID, state)

	text := FormatSmartLinkPreview(
		state.Data[KeyIOSUrl],
		state.Data[KeyAndroidUrl],
		state.Data[KeyDefaultUrl],
	)
	msg := tgbotapi.NewMessage(chatID, text)
	msg.ParseMode = "HTML"
	msg.ReplyMarkup = GetSmartLinkConfirmKeyboard()
	sent, _ := h.bot.api.Send(msg)
	state.MessageID = sent.MessageID
	h.bot.conversations.SetState(userID, state)
}

// handleSmartLinkCallback handles SmartLink inline button callbacks
func (h *Handlers) handleSmartLinkCallback(callback *tgbotapi.CallbackQuery, action string) {
	userID := callback.From.ID
	chatID := callback.Message.Chat.ID
	state := h.bot.conversations.GetState(userID)

	// Handle cancel without state check
	if action == "smartlink_cancel" {
		h.bot.conversations.ClearState(userID)
		h.bot.SendMessage(chatID, MsgSmartLinkCancelled)
		h.bot.api.Send(tgbotapi.NewCallback(callback.ID, "Отменено"))
		return
	}

	// For other actions, state is required
	if state == nil {
		h.bot.api.Send(tgbotapi.NewCallbackWithAlert(callback.ID, "Сессия истекла. Начните заново с /smartlink"))
		return
	}

	switch action {
	case "smartlink_skip_ios":
		state.Data[KeyIOSUrl] = ""
		h.advanceToAndroidStep(chatID, userID, state)
		h.bot.api.Send(tgbotapi.NewCallback(callback.ID, "iOS пропущен"))

	case "smartlink_skip_android":
		state.Data[KeyAndroidUrl] = ""
		h.advanceToDefaultStep(chatID, userID, state)
		h.bot.api.Send(tgbotapi.NewCallback(callback.ID, "Android пропущен"))

	case "smartlink_confirm":
		h.confirmSmartLink(callback, state)

	case "smartlink_edit_ios":
		state.Step = StepSmartLinkIOS
		h.bot.conversations.SetState(userID, state)
		msg := tgbotapi.NewMessage(chatID, "📱 Введите новую ссылку для iOS:")
		msg.ReplyMarkup = GetSmartLinkIOSKeyboard()
		h.bot.api.Send(msg)
		h.bot.api.Send(tgbotapi.NewCallback(callback.ID, ""))

	case "smartlink_edit_android":
		state.Step = StepSmartLinkAndroid
		h.bot.conversations.SetState(userID, state)
		msg := tgbotapi.NewMessage(chatID, "🤖 Введите новую ссылку для Android:")
		msg.ReplyMarkup = GetSmartLinkAndroidKeyboard()
		h.bot.api.Send(msg)
		h.bot.api.Send(tgbotapi.NewCallback(callback.ID, ""))

	case "smartlink_edit_default":
		state.Step = StepSmartLinkDefault
		h.bot.conversations.SetState(userID, state)
		msg := tgbotapi.NewMessage(chatID, "🌐 Введите новую ссылку по умолчанию:")
		msg.ReplyMarkup = GetSmartLinkDefaultKeyboard()
		h.bot.api.Send(msg)
		h.bot.api.Send(tgbotapi.NewCallback(callback.ID, ""))
	}
}

// confirmSmartLink creates the SmartLink after confirmation
func (h *Handlers) confirmSmartLink(callback *tgbotapi.CallbackQuery, state *ConversationState) {
	userID := callback.From.ID
	chatID := callback.Message.Chat.ID

	// Validate default URL is present
	if state.Data[KeyDefaultUrl] == "" {
		h.bot.api.Send(tgbotapi.NewCallbackWithAlert(callback.ID, "Требуется ссылка по умолчанию!"))
		return
	}

	// Clear conversation state
	h.bot.conversations.ClearState(userID)

	// Build SmartLinkConfig
	config := &storage.SmartLinkConfig{
		IOSUrl:     state.Data[KeyIOSUrl],
		AndroidUrl: state.Data[KeyAndroidUrl],
		DefaultUrl: state.Data[KeyDefaultUrl],
	}

	// Send checking message
	checkingMsg := tgbotapi.NewMessage(chatID, "🔍 Проверяю ссылки на безопасность...")
	checkingMsg.ParseMode = "HTML"
	sent, err := h.bot.api.Send(checkingMsg)
	if err != nil {
		h.bot.logger.Error("Failed to send checking message: %v", err)
		return
	}

	h.bot.api.Send(tgbotapi.NewCallback(callback.ID, "Создаю SmartLink..."))

	// Reuse existing createShortLink method
	h.createShortLink(chatID, userID, state.Data[KeyDefaultUrl], config, sent.MessageID)
}

// HandlePay handles /pay command
func (h *Handlers) HandlePay(message *tgbotapi.Message) {
	// Check if user already has active subscription
	user, _ := h.bot.postgres.GetUser(message.From.ID)
	if user != nil && user.IsSubscribed() {
		until := ""
		if user.SubscriptionUntil != nil {
			until = user.SubscriptionUntil.Format("02.01.2006")
		}
		h.bot.SendMessage(message.Chat.ID, "✅ У вас уже есть Premium подписка до "+until)
		return
	}

	// Create inline keyboard with payment options
	keyboard := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData(
				fmt.Sprintf("⭐ %d Stars — Месяц", h.bot.config.StarsMonthly),
				"pay_monthly",
			),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData(
				fmt.Sprintf("⭐ %d Stars — Год (выгодно!)", h.bot.config.StarsYearly),
				"pay_yearly",
			),
		),
	)

	msg := tgbotapi.NewMessage(message.Chat.ID,
		"💎 *Premium подписка*\n\n"+
			"Получите полный доступ:\n"+
			"• Безлимитные ссылки\n"+
			"• Smart Links (iOS/Android)\n"+
			"• Без рекламы\n"+
			"• Вечные ссылки\n"+
			"• UTM аналитика\n\n"+
			"Выберите план:")
	msg.ReplyMarkup = keyboard
	msg.ParseMode = "Markdown"
	h.bot.api.Send(msg)
}

// createShortLink creates a short link via API
func (h *Handlers) createShortLink(chatID, userID int64, longURL string, smartConfig *storage.SmartLinkConfig, checkingMessageID int) {
	// Check free tier limits
	user, _ := h.bot.postgres.GetUser(userID)
	if user != nil && user.IsFreeUser() {
		linkCount, _ := h.bot.postgres.CountUserLinks(userID)
		if linkCount >= h.bot.config.FreeTierLinks {
			msg := FormatLimitReached(linkCount, h.bot.config.FreeTierLinks)
			h.bot.EditMessage(chatID, checkingMessageID, msg)
			return
		}
	}

	// Animated step 2: analyzing security
	time.Sleep(300 * time.Millisecond)
	h.bot.EditMessage(chatID, checkingMessageID, "🔍 Анализирую безопасность...")

	// Prepare API request
	reqBody := map[string]interface{}{
		"long_url": longURL,
		"user_id":  userID,
	}
	if smartConfig != nil {
		reqBody["smart_link_config"] = smartConfig
	}

	jsonData, _ := json.Marshal(reqBody)

	// Call internal API (use Docker service name 'api' instead of localhost)
	apiURL := fmt.Sprintf("http://api:%s/api/shorten", h.bot.config.APIPort)

	// Create HTTP request with API key
	req, err := http.NewRequest("POST", apiURL, bytes.NewBuffer(jsonData))
	if err != nil {
		h.bot.logger.Error("Failed to create request: %v", err)
		h.bot.EditMessage(chatID, checkingMessageID, "❌ Ошибка при создании ссылки. Попробуйте позже.")
		return
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-Key", os.Getenv("INTERNAL_API_KEY"))

	// Animated step 3: creating link
	time.Sleep(200 * time.Millisecond)
	h.bot.EditMessage(chatID, checkingMessageID, "🔗 Создаю короткую ссылку...")

	// Create HTTP client with timeout
	client := &http.Client{
		Timeout: 10 * time.Second,
	}

	resp, err := client.Do(req)
	if err != nil {
		h.bot.logger.Error("API call failed: %v", err)
		h.bot.EditMessage(chatID, checkingMessageID, "❌ Ошибка при создании ссылки. Попробуйте позже.")
		return
	}
	defer resp.Body.Close()

	// Parse unified JSON response
	var apiResp APIResponse
	if err := json.NewDecoder(resp.Body).Decode(&apiResp); err != nil {
		h.bot.logger.Error("Failed to parse API response: %v", err)
		h.bot.EditMessage(chatID, checkingMessageID, "❌ Ошибка при создании ссылки. Попробуйте позже.")
		return
	}

	// Handle error response
	if !apiResp.Success {
		if apiResp.Error == nil {
			h.bot.EditMessage(chatID, checkingMessageID, "❌ Не удалось создать ссылку")
			return
		}

		// Check if it's a safety error
		if apiResp.Error.Code == "URL_UNSAFE" {
			// Extract threat from message "URL небезопасен: MALWARE"
			threat := apiResp.Error.Message
			if idx := strings.Index(threat, ": "); idx != -1 {
				threat = threat[idx+2:]
			}
			h.handleUnsafeURL(chatID, checkingMessageID, threat)
			return
		}

		// Show user-friendly error message from API
		errorMsg := fmt.Sprintf("❌ %s", apiResp.Error.Message)
		h.bot.EditMessage(chatID, checkingMessageID, errorMsg)
		return
	}

	// Parse success data
	var result struct {
		ShortCode string    `json:"short_code"`
		ShortURL  string    `json:"short_url"`
		LongURL   string    `json:"long_url"`
		CreatedAt time.Time `json:"created_at"`
	}
	if err := json.Unmarshal(apiResp.Data, &result); err != nil {
		h.bot.logger.Error("Failed to parse link data: %v", err)
		h.bot.EditMessage(chatID, checkingMessageID, "❌ Ошибка при создании ссылки")
		return
	}

	linkText := FormatLinkCreated(result.ShortURL, result.LongURL, result.ShortCode)

	// Edit message with result and Inline Keyboard
	keyboard := GetLinkActionsKeyboard(result.ShortURL)
	h.bot.EditMessageWithKeyboard(chatID, checkingMessageID, linkText, keyboard)

	// Progressive limit warning for free users (soft, informative tone)
	if user != nil && user.IsFreeUser() {
		linkCount, _ := h.bot.postgres.CountUserLinks(userID)
		remaining := h.bot.config.FreeTierLinks - linkCount
		if remaining == 1 {
			// Soft warning
			warningMsg := tgbotapi.NewMessage(chatID, "📊 <b>Осталась 1 ссылка</b>\n\nПосле неё — Premium за 19₽/мес с безлимитом и вечным хранением.")
			warningMsg.ParseMode = "HTML"
			warningMsg.ReplyMarkup = GetUpgradeKeyboard()
			h.bot.api.Send(warningMsg)
		} else if remaining == 0 {
			// Last link - celebratory tone
			warningMsg := tgbotapi.NewMessage(chatID, "🎉 <b>Все бесплатные ссылки использованы!</b>\n\nСпасибо за доверие. Хотите продолжить?")
			warningMsg.ParseMode = "HTML"
			warningMsg.ReplyMarkup = GetUpgradeKeyboard()
			h.bot.api.Send(warningMsg)
		}
	}
}

// handleUnsafeURL handles unsafe URL detection
func (h *Handlers) handleUnsafeURL(chatID int64, messageID int, threat string) {
	var threatText string
	switch threat {
	case "MALWARE":
		threatText = "вредоносный сайт (вирусы, трояны)"
	case "SOCIAL_ENGINEERING":
		threatText = "фишинговый сайт (кража данных)"
	case "UNWANTED_SOFTWARE":
		threatText = "нежелательное ПО"
	default:
		threatText = "опасный ресурс"
	}

	msg := fmt.Sprintf(`⛔️ <b>Доступ заблокирован</b>

Эта ссылка ведёт на %s.

🛡 Мы заботимся о безопасности наших пользователей и не можем сократить такие ссылки.`, threatText)

	h.bot.EditMessage(chatID, messageID, msg)
}

// HandleCallback routes callback queries to appropriate handlers
func (h *Handlers) HandleCallback(callback *tgbotapi.CallbackQuery) {
	data := callback.Data

	// Route by callback data prefix
	if data == "demo_link" {
		h.handleDemoLinkCallback(callback)
	} else if strings.HasPrefix(data, "smartlink_") {
		// SmartLink builder callbacks
		h.handleSmartLinkCallback(callback, data)
	} else if strings.HasPrefix(data, "copy_") {
		shortCode := strings.TrimPrefix(data, "copy_")
		h.handleCopyCallback(callback, shortCode)
	} else if strings.HasPrefix(data, "qr_") {
		shortCode := strings.TrimPrefix(data, "qr_")
		h.handleQRCallback(callback, shortCode)
	} else if strings.HasPrefix(data, "stats_") {
		shortCode := strings.TrimPrefix(data, "stats_")
		h.handleStatsCallback(callback, shortCode)
	} else if strings.HasPrefix(data, "delete_") {
		shortCode := strings.TrimPrefix(data, "delete_")
		h.handleDeleteCallback(callback, shortCode)
	} else if strings.HasPrefix(data, "confirm_delete_") {
		shortCode := strings.TrimPrefix(data, "confirm_delete_")
		h.handleConfirmDeleteCallback(callback, shortCode)
	} else if strings.HasPrefix(data, "extend_") {
		shortCode := strings.TrimPrefix(data, "extend_")
		h.handleExtendCallback(callback, shortCode)
	} else if strings.HasPrefix(data, "why_blocked_") {
		h.handleWhyBlockedCallback(callback)
	} else if data == "back_to_list" {
		h.handleBackToListCallback(callback)
	} else if data == "dismiss_warning" {
		h.handleDismissWarningCallback(callback)
	} else if data == "upgrade_premium" {
		h.handleUpgradePremiumCallback(callback)
	} else if data == "create_new" {
		h.handleCreateNewCallback(callback)
	} else if strings.HasPrefix(data, "report_") {
		// Parse report callback: report_<reason>_<shortCode>
		parts := strings.SplitN(strings.TrimPrefix(data, "report_"), "_", 2)
		if len(parts) == 2 {
			reason := parts[0]
			shortCode := parts[1]
			h.handleReportReasonCallback(callback, reason, shortCode)
		}
	} else if strings.HasPrefix(data, "pay_") {
		// Telegram Stars payment callbacks
		h.HandlePayCallback(callback)
	}
}

// handleStatsCallback shows link statistics
func (h *Handlers) handleStatsCallback(callback *tgbotapi.CallbackQuery, shortCode string) {
	stats, err := h.bot.postgres.GetLinkStats(shortCode)
	if err != nil || stats == nil {
		alert := tgbotapi.NewCallbackWithAlert(callback.ID, "Ошибка при загрузке статистики")
		h.bot.api.Send(alert)
		return
	}

	// Format clicks by date
	var clicksByDate []string
	for i, cbd := range stats.ClicksByDate {
		if i >= 7 {
			break
		}
		clicksByDate = append(clicksByDate, fmt.Sprintf("  %s: %d", cbd.Date.Format("02.01"), cbd.Count))
	}

	statsText := FormatStats(stats.ShortCode, stats.LongURL, stats.TotalClicks, clicksByDate)

	// Edit message to show stats with back button
	edit := tgbotapi.NewEditMessageText(
		callback.Message.Chat.ID,
		callback.Message.MessageID,
		statsText,
	)
	edit.ParseMode = "HTML"
	keyboard := GetStatsBackKeyboard()
	edit.ReplyMarkup = &keyboard
	h.bot.api.Send(edit)
}

// handleDeleteCallback shows delete confirmation
func (h *Handlers) handleDeleteCallback(callback *tgbotapi.CallbackQuery, shortCode string) {
	// Get link information
	link, err := h.bot.postgres.GetLink(shortCode)
	if err != nil || link == nil {
		alert := tgbotapi.NewCallbackWithAlert(callback.ID, MsgLinkNotFoundOrNoAccess)
		h.bot.api.Send(alert)
		return
	}

	// Check ownership
	isOwner, _ := h.bot.postgres.CheckLinkOwnership(shortCode, callback.From.ID)
	if !isOwner {
		alert := tgbotapi.NewCallbackWithAlert(callback.ID, MsgLinkNotFoundOrNoAccess)
		h.bot.api.Send(alert)
		return
	}

	// Get click count
	clicks, _ := h.bot.redis.GetClickCount(shortCode)

	shortURL := fmt.Sprintf("%s/%s", h.bot.config.GetBaseURL(), shortCode)
	confirmText := FormatDeleteConfirmation(shortURL, link.LongURL, int(clicks))

	// Edit message to show confirmation
	edit := tgbotapi.NewEditMessageText(
		callback.Message.Chat.ID,
		callback.Message.MessageID,
		confirmText,
	)
	edit.ParseMode = "HTML"
	keyboard := GetDeleteConfirmKeyboard(shortCode)
	edit.ReplyMarkup = &keyboard
	h.bot.api.Send(edit)
}

// handleConfirmDeleteCallback soft-deletes the link using LinkService
func (h *Handlers) handleConfirmDeleteCallback(callback *tgbotapi.CallbackQuery, shortCode string) {
	// Use LinkService for soft delete (handles ownership check, Redis cleanup, event creation)
	if h.bot.linkService != nil {
		err := h.bot.linkService.SoftDeleteLink(shortCode, callback.From.ID)
		if err != nil {
			h.bot.logger.Error("Failed to soft delete link %s: %v", shortCode, err)
			alert := tgbotapi.NewCallbackWithAlert(callback.ID, MsgDeleteError)
			h.bot.api.Send(alert)
			return
		}
	} else {
		// Fallback to old behavior if LinkService not configured (should not happen)
		h.bot.logger.Warn("LinkService not configured, using legacy delete")
		err := h.bot.postgres.SoftDeleteLink(shortCode, callback.From.ID)
		if err != nil {
			h.bot.logger.Error("Failed to delete link %s: %v", shortCode, err)
			alert := tgbotapi.NewCallbackWithAlert(callback.ID, MsgDeleteError)
			h.bot.api.Send(alert)
			return
		}
		h.bot.redis.DeleteLink(shortCode)
	}

	// Edit message to show success
	edit := tgbotapi.NewEditMessageText(
		callback.Message.Chat.ID,
		callback.Message.MessageID,
		MsgLinkDeleted,
	)
	edit.ParseMode = "HTML"
	h.bot.api.Send(edit)
}

// handleBackToListCallback returns to links list
func (h *Handlers) handleBackToListCallback(callback *tgbotapi.CallbackQuery) {
	// Delete current message
	h.bot.DeleteMessage(callback.Message.Chat.ID, callback.Message.MessageID)

	// Re-invoke /mylinks
	fakeMessage := &tgbotapi.Message{
		Chat: callback.Message.Chat,
		From: callback.From,
		Text: "/mylinks",
	}
	h.HandleMyLinks(fakeMessage)
}

// isUserBlocked checks if user is blocked and returns appropriate message
func (h *Handlers) isUserBlocked(userID int64) (bool, string) {
	user, err := h.bot.postgres.GetUser(userID)
	if err != nil {
		h.bot.logger.Error("Failed to check user blocked status: %v", err)
		return false, ""
	}

	if user == nil || !user.IsBlocked {
		return false, ""
	}

	// User is blocked
	if user.BlockType == "full" {
		return true, "⛔️ Ваш аккаунт заблокирован. Все ваши ссылки деактивированы."
	}

	// Soft block - can't create new links
	return true, "⛔️ Вы не можете создавать новые ссылки. Существующие ссылки продолжают работать."
}

// handleDismissWarningCallback dismisses the upgrade warning
func (h *Handlers) handleDismissWarningCallback(callback *tgbotapi.CallbackQuery) {
	h.bot.DeleteMessage(callback.Message.Chat.ID, callback.Message.MessageID)
	h.bot.api.Send(tgbotapi.NewCallback(callback.ID, ""))
}

// handleUpgradePremiumCallback shows premium info
func (h *Handlers) handleUpgradePremiumCallback(callback *tgbotapi.CallbackQuery) {
	h.bot.DeleteMessage(callback.Message.Chat.ID, callback.Message.MessageID)

	// Show payment info
	msg := tgbotapi.NewMessage(callback.Message.Chat.ID, `💎 <b>Premium подписка</b>

🎁 <b>Первый месяц всего 1₽!</b>

Что входит:
✅ Безлимитные ссылки
✅ Ссылки живут вечно
✅ Smart Links (iOS/Android)
✅ Детальная аналитика

Выберите тариф:
• 19₽/месяц
• 190₽/год (экономия 2 месяца!)`)
	msg.ParseMode = "HTML"
	h.bot.api.Send(msg)
}

// handleExtendCallback shows how to extend link
func (h *Handlers) handleExtendCallback(callback *tgbotapi.CallbackQuery, shortCode string) {
	alert := tgbotapi.NewCallbackWithAlert(callback.ID, "💎 Продление доступно для Premium\n\nПерейдите на Premium чтобы ваши ссылки жили вечно!")
	h.bot.api.Send(alert)
}

// handleWhyBlockedCallback explains why link is blocked
func (h *Handlers) handleWhyBlockedCallback(callback *tgbotapi.CallbackQuery) {
	alert := tgbotapi.NewCallbackWithAlert(callback.ID, "Ссылка заблокирована администратором.\n\nЕсли вы считаете это ошибкой, напишите в поддержку.")
	h.bot.api.Send(alert)
}

// handleCreateNewCallback prompts to create new link
func (h *Handlers) handleCreateNewCallback(callback *tgbotapi.CallbackQuery) {
	h.bot.api.Send(tgbotapi.NewCallback(callback.ID, ""))
	msg := tgbotapi.NewMessage(callback.Message.Chat.ID, "🔗 Отправьте новую ссылку для сокращения:")
	h.bot.api.Send(msg)
}

// HandleReport handles /report command
func (h *Handlers) HandleReport(message *tgbotapi.Message) {
	args := message.CommandArguments()
	if args == "" {
		h.bot.SendMessage(message.Chat.ID, `⚠️ <b>Сообщить о нарушении</b>

Использование: <code>/report &lt;код ссылки&gt;</code>

Пример: <code>/report abc123</code>

Код ссылки — это часть после link19.ru/
Например, для link19.ru/abc123 код будет abc123

Также вы можете сообщить о нарушении на сайте:
https://link19.ru/report`)
		return
	}

	shortCode := strings.TrimSpace(args)

	// Show reason selection keyboard
	msg := tgbotapi.NewMessage(message.Chat.ID, fmt.Sprintf(`🚨 <b>Жалоба на ссылку %s</b>

Выберите причину жалобы:`, shortCode))
	msg.ParseMode = "HTML"
	msg.ReplyMarkup = GetReportReasonKeyboard(shortCode)
	h.bot.api.Send(msg)
}

// handleReportReasonCallback handles report reason selection
func (h *Handlers) handleReportReasonCallback(callback *tgbotapi.CallbackQuery, reason, shortCode string) {
	// Map reason to API format
	reasonMap := map[string]string{
		"phishing": "phishing",
		"malware":  "malware",
		"scam":     "scam",
		"spam":     "spam",
		"other":    "other",
	}

	apiReason, ok := reasonMap[reason]
	if !ok {
		alert := tgbotapi.NewCallbackWithAlert(callback.ID, "Неизвестная причина")
		h.bot.api.Send(alert)
		return
	}

	// Submit report via API
	reportData := map[string]string{
		"short_code": shortCode,
		"reason":     apiReason,
	}
	jsonData, _ := json.Marshal(reportData)

	apiURL := fmt.Sprintf("http://localhost:%s/api/report", h.bot.config.APIPort)
	resp, err := http.Post(apiURL, "application/json", bytes.NewBuffer(jsonData))
	if err != nil {
		h.bot.logger.Error("Failed to submit report: %v", err)
		alert := tgbotapi.NewCallbackWithAlert(callback.ID, "Ошибка при отправке жалобы. Попробуйте позже.")
		h.bot.api.Send(alert)
		return
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)

	if resp.StatusCode == http.StatusCreated || resp.StatusCode == http.StatusOK {
		// Parse response to get report ID
		var result map[string]interface{}
		json.Unmarshal(body, &result)

		reportID := ""
		if id, ok := result["report_id"].(string); ok {
			reportID = id
		}

		// Update message to show success
		successText := fmt.Sprintf(`✅ <b>Жалоба отправлена</b>

Спасибо за сообщение! Мы проверим ссылку <code>%s</code> в ближайшее время.

ID жалобы: <code>%s</code>`, shortCode, reportID)

		edit := tgbotapi.NewEditMessageText(
			callback.Message.Chat.ID,
			callback.Message.MessageID,
			successText,
		)
		edit.ParseMode = "HTML"
		h.bot.api.Send(edit)
	} else if resp.StatusCode == http.StatusTooManyRequests {
		alert := tgbotapi.NewCallbackWithAlert(callback.ID, "Слишком много жалоб. Попробуйте позже.")
		h.bot.api.Send(alert)
	} else {
		h.bot.logger.Error("Report API error: %d %s", resp.StatusCode, string(body))
		alert := tgbotapi.NewCallbackWithAlert(callback.ID, "Ошибка при отправке жалобы")
		h.bot.api.Send(alert)
	}
}

// handleDemoLinkCallback sends a demo URL for user to try
func (h *Handlers) handleDemoLinkCallback(callback *tgbotapi.CallbackQuery) {
	h.bot.api.Send(tgbotapi.NewCallback(callback.ID, ""))

	demoURL := "https://github.com/anthropics/anthropic-cookbook"
	msg := tgbotapi.NewMessage(callback.Message.Chat.ID,
		fmt.Sprintf("Попробуй сократить эту ссылку:\n\n<code>%s</code>\n\n☝️ Нажми на неё, чтобы скопировать, и отправь мне!", demoURL))
	msg.ParseMode = "HTML"
	h.bot.api.Send(msg)
}

// handleCopyCallback sends the short URL in a code block for easy copying
func (h *Handlers) handleCopyCallback(callback *tgbotapi.CallbackQuery, shortCode string) {
	shortURL := fmt.Sprintf("%s/%s", h.bot.config.GetBaseURL(), shortCode)

	// Send URL in code block for easy tap-to-copy
	msg := tgbotapi.NewMessage(callback.Message.Chat.ID,
		fmt.Sprintf("<code>%s</code>\n\n☝️ Нажми на ссылку, чтобы скопировать", shortURL))
	msg.ParseMode = "HTML"
	h.bot.api.Send(msg)

	// Toast notification
	h.bot.api.Send(tgbotapi.NewCallback(callback.ID, "Ссылка готова к копированию"))
}

// handleQRCallback generates and sends QR code for the short link
func (h *Handlers) handleQRCallback(callback *tgbotapi.CallbackQuery, shortCode string) {
	// Verify link exists
	link, err := h.bot.postgres.GetLink(shortCode)
	if err != nil || link == nil {
		alert := tgbotapi.NewCallbackWithAlert(callback.ID, "Ссылка не найдена")
		h.bot.api.Send(alert)
		return
	}

	shortURL := fmt.Sprintf("%s/%s", h.bot.config.GetBaseURL(), shortCode)

	// Generate QR code
	png, err := h.bot.GenerateQRCode(shortURL)
	if err != nil {
		h.bot.logger.Error("Failed to generate QR code: %v", err)
		alert := tgbotapi.NewCallbackWithAlert(callback.ID, "Ошибка генерации QR-кода")
		h.bot.api.Send(alert)
		return
	}

	// Send as photo
	photoBytes := tgbotapi.FileBytes{
		Name:  fmt.Sprintf("qr_%s.png", shortCode),
		Bytes: png,
	}
	photo := tgbotapi.NewPhoto(callback.Message.Chat.ID, photoBytes)
	photo.Caption = fmt.Sprintf("📎 QR-код для %s", shortURL)

	h.bot.api.Send(photo)
	h.bot.api.Send(tgbotapi.NewCallback(callback.ID, ""))
}

// ============== Telegram Stars Payment Handlers ==============

// sendPaymentInvoice sends an invoice directly (used from deep links)
func (h *Handlers) sendPaymentInvoice(chatID int64, plan string) {
	var title, description string
	var amount int

	switch plan {
	case "monthly":
		title = "Premium Monthly"
		description = "Подписка на 1 месяц"
		amount = h.bot.config.StarsMonthly
	case "yearly":
		title = "Premium Yearly"
		description = "Подписка на 1 год (выгодно!)"
		amount = h.bot.config.StarsYearly
	default:
		return
	}

	invoice := tgbotapi.InvoiceConfig{
		BaseChat:            tgbotapi.BaseChat{ChatID: chatID},
		Title:               title,
		Description:         description,
		Payload:             plan,
		ProviderToken:       "", // Empty for Telegram Stars
		Currency:            "XTR",
		Prices:              []tgbotapi.LabeledPrice{{Label: title, Amount: amount}},
		SuggestedTipAmounts: []int{},
	}

	_, err := h.bot.api.Send(invoice)
	if err != nil {
		h.bot.logger.Error("Failed to send invoice from deep link: %v", err)
		h.bot.SendMessage(chatID, "Ошибка создания платежа. Попробуйте позже.")
	}
}

// HandlePayCallback creates an Invoice when user selects a subscription plan
func (h *Handlers) HandlePayCallback(callback *tgbotapi.CallbackQuery) {
	var title, description string
	var amount int
	var payload string

	switch callback.Data {
	case "pay_monthly":
		title = "Premium Monthly"
		description = "Подписка на 1 месяц"
		amount = h.bot.config.StarsMonthly
		payload = "monthly"
	case "pay_yearly":
		title = "Premium Yearly"
		description = "Подписка на 1 год (выгодно!)"
		amount = h.bot.config.StarsYearly
		payload = "yearly"
	default:
		return
	}

	// Create Invoice using Telegram Stars (XTR currency)
	invoice := tgbotapi.InvoiceConfig{
		BaseChat:            tgbotapi.BaseChat{ChatID: callback.Message.Chat.ID},
		Title:               title,
		Description:         description,
		Payload:             payload,
		ProviderToken:       "", // Empty for Telegram Stars
		Currency:            "XTR", // Telegram Stars
		Prices:              []tgbotapi.LabeledPrice{{Label: title, Amount: amount}},
		SuggestedTipAmounts: []int{}, // Required for XTR
	}

	_, err := h.bot.api.Send(invoice)
	if err != nil {
		h.bot.logger.Error("Failed to send invoice: %v", err)
		h.bot.api.Send(tgbotapi.NewCallbackWithAlert(callback.ID, "Ошибка создания платежа. Попробуйте позже."))
		return
	}

	h.bot.api.Send(tgbotapi.NewCallback(callback.ID, ""))
}

// HandlePreCheckoutQuery validates the payment before processing
func (h *Handlers) HandlePreCheckoutQuery(query *tgbotapi.PreCheckoutQuery) {
	// Validate payload
	if query.InvoicePayload != "monthly" && query.InvoicePayload != "yearly" {
		h.bot.api.Request(tgbotapi.PreCheckoutConfig{
			PreCheckoutQueryID: query.ID,
			OK:                 false,
			ErrorMessage:       "Неизвестный тип подписки",
		})
		return
	}

	// All good - approve the payment
	h.bot.api.Request(tgbotapi.PreCheckoutConfig{
		PreCheckoutQueryID: query.ID,
		OK:                 true,
	})
}

// HandleSuccessfulPayment activates the subscription after successful payment
func (h *Handlers) HandleSuccessfulPayment(message *tgbotapi.Message) {
	payment := message.SuccessfulPayment
	userID := message.From.ID

	// Determine subscription type and duration
	var subType string
	var duration time.Duration

	switch payment.InvoicePayload {
	case "monthly":
		subType = "monthly"
		duration = 30 * 24 * time.Hour
	case "yearly":
		subType = "yearly"
		duration = 365 * 24 * time.Hour
	default:
		h.bot.logger.Error("Unknown payment payload: %s", payment.InvoicePayload)
		return
	}

	// Calculate subscription end date
	until := time.Now().Add(duration)

	// Activate subscription
	err := h.bot.postgres.UpdateSubscription(userID, subType, until)
	if err != nil {
		h.bot.logger.Error("Failed to activate subscription for user %d: %v", userID, err)
		h.bot.SendMessage(message.Chat.ID,
			"❌ Ошибка активации подписки. Платёж получен, напишите в поддержку для активации.")
		return
	}

	// Save payment record with charge ID for refund tracking
	h.bot.postgres.CreatePayment(&storage.Payment{
		UserID:            userID,
		Amount:            payment.TotalAmount,
		Currency:          payment.Currency,
		Status:            "completed",
		Provider:          "telegram_stars",
		ProviderPaymentID: payment.TelegramPaymentChargeID,
	})

	h.bot.logger.Info("Subscription activated for user %d: %s until %s", userID, subType, until.Format("2006-01-02"))

	// Send confirmation message
	msg := tgbotapi.NewMessage(message.Chat.ID, fmt.Sprintf(
		"🎉 *Поздравляем!*\n\n"+
			"Premium подписка активирована до %s!\n\n"+
			"Теперь вам доступны:\n"+
			"• Безлимитные ссылки\n"+
			"• Smart Links (iOS/Android)\n"+
			"• Без рекламы\n"+
			"• Вечные ссылки\n"+
			"• UTM аналитика\n\n"+
			"Спасибо за поддержку! 💎",
		until.Format("02.01.2006"),
	))
	msg.ParseMode = "Markdown"
	h.bot.api.Send(msg)
}
