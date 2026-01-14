package bot

import (
	"fmt"
	"strings"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

// WebAppInfo contains information about a Web App (Bot API 6.0+)
type WebAppInfo struct {
	URL string `json:"url"`
}

// WebAppButton is an InlineKeyboardButton with WebApp support
type WebAppButton struct {
	Text   string      `json:"text"`
	WebApp *WebAppInfo `json:"web_app,omitempty"`
}

// WebAppKeyboardMarkup wraps InlineKeyboardMarkup with WebApp button support
type WebAppKeyboardMarkup struct {
	InlineKeyboard [][]WebAppButton `json:"inline_keyboard"`
}

// GetMainKeyboard returns the main Reply Keyboard with bot commands
func GetMainKeyboard() tgbotapi.ReplyKeyboardMarkup {
	return tgbotapi.NewReplyKeyboard(
		tgbotapi.NewKeyboardButtonRow(
			tgbotapi.NewKeyboardButton("🔗 Создать ссылку"),
			tgbotapi.NewKeyboardButton("📊 Моя статистика"),
		),
		tgbotapi.NewKeyboardButtonRow(
			tgbotapi.NewKeyboardButton("💎 Premium за 19₽"),
			tgbotapi.NewKeyboardButton("❓ Помощь"),
		),
	)
}

// GetStartKeyboard returns Inline Keyboard for /start with demo button
func GetStartKeyboard() tgbotapi.InlineKeyboardMarkup {
	return tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("🎯 Попробовать пример", "demo_link"),
		),
	)
}

// GetLinkActionsKeyboard returns Inline Keyboard for link actions (improved AAA UX)
func GetLinkActionsKeyboard(shortURL string) tgbotapi.InlineKeyboardMarkup {
	// Extract short code from URL for callbacks
	parts := strings.Split(shortURL, "/")
	shortCode := parts[len(parts)-1]

	return tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("📋 Копировать", fmt.Sprintf("copy_%s", shortCode)),
			tgbotapi.NewInlineKeyboardButtonSwitch("📤 Поделиться", shortURL),
			tgbotapi.NewInlineKeyboardButtonData("📎 QR", fmt.Sprintf("qr_%s", shortCode)),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("📊 Статистика", fmt.Sprintf("stats_%s", shortCode)),
			tgbotapi.NewInlineKeyboardButtonData("🗑 Удалить", fmt.Sprintf("delete_%s", shortCode)),
		),
	)
}

// GetLinkManagementKeyboard returns Inline Keyboard for managing a link (stats and delete)
func GetLinkManagementKeyboard(shortCode string) tgbotapi.InlineKeyboardMarkup {
	return tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("📊 Статистика", fmt.Sprintf("stats_%s", shortCode)),
			tgbotapi.NewInlineKeyboardButtonData("🗑 Удалить", fmt.Sprintf("delete_%s", shortCode)),
		),
	)
}

// GetDeleteConfirmKeyboard returns Inline Keyboard for delete confirmation
func GetDeleteConfirmKeyboard(shortCode string) tgbotapi.InlineKeyboardMarkup {
	return tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("✅ Да, удалить", fmt.Sprintf("confirm_delete_%s", shortCode)),
			tgbotapi.NewInlineKeyboardButtonData("❌ Отмена", "back_to_list"),
		),
	)
}

// GetStatsBackKeyboard returns Inline Keyboard with back button for stats view
func GetStatsBackKeyboard() tgbotapi.InlineKeyboardMarkup {
	return tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("◀️ Назад к списку", "back_to_list"),
		),
	)
}

// GetUpgradeKeyboard returns Inline Keyboard with upgrade CTA
func GetUpgradeKeyboard() tgbotapi.InlineKeyboardMarkup {
	return tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("💎 Попробовать Premium за 1₽", "upgrade_premium"),
			tgbotapi.NewInlineKeyboardButtonData("❌", "dismiss_warning"),
		),
	)
}

// GetLinkManagementKeyboardWithState returns context-aware keyboard based on link state
func GetLinkManagementKeyboardWithState(shortCode string, isExpiring bool, isExpired bool, isBlocked bool) tgbotapi.InlineKeyboardMarkup {
	if isBlocked {
		// Blocked link: only delete and info
		return tgbotapi.NewInlineKeyboardMarkup(
			tgbotapi.NewInlineKeyboardRow(
				tgbotapi.NewInlineKeyboardButtonData("ℹ️ Почему?", fmt.Sprintf("why_blocked_%s", shortCode)),
				tgbotapi.NewInlineKeyboardButtonData("🗑 Удалить", fmt.Sprintf("delete_%s", shortCode)),
			),
		)
	}

	if isExpired {
		// Expired link: delete and create new
		return tgbotapi.NewInlineKeyboardMarkup(
			tgbotapi.NewInlineKeyboardRow(
				tgbotapi.NewInlineKeyboardButtonData("🗑 Удалить", fmt.Sprintf("delete_%s", shortCode)),
				tgbotapi.NewInlineKeyboardButtonData("🔄 Создать новую", "create_new"),
			),
		)
	}

	if isExpiring {
		// Expiring soon: extend option first
		return tgbotapi.NewInlineKeyboardMarkup(
			tgbotapi.NewInlineKeyboardRow(
				tgbotapi.NewInlineKeyboardButtonData("⏰ Продлить", fmt.Sprintf("extend_%s", shortCode)),
				tgbotapi.NewInlineKeyboardButtonData("📊 Статистика", fmt.Sprintf("stats_%s", shortCode)),
			),
			tgbotapi.NewInlineKeyboardRow(
				tgbotapi.NewInlineKeyboardButtonData("🗑 Удалить", fmt.Sprintf("delete_%s", shortCode)),
			),
		)
	}

	// Active link: standard options
	return tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("📊 Статистика", fmt.Sprintf("stats_%s", shortCode)),
			tgbotapi.NewInlineKeyboardButtonData("🗑 Удалить", fmt.Sprintf("delete_%s", shortCode)),
		),
	)
}

// GetReportReasonKeyboard returns Inline Keyboard for selecting report reason
func GetReportReasonKeyboard(shortCode string) tgbotapi.InlineKeyboardMarkup {
	return tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("🎣 Фишинг", fmt.Sprintf("report_phishing_%s", shortCode)),
			tgbotapi.NewInlineKeyboardButtonData("🦠 Вирус", fmt.Sprintf("report_malware_%s", shortCode)),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("💰 Мошенничество", fmt.Sprintf("report_scam_%s", shortCode)),
			tgbotapi.NewInlineKeyboardButtonData("📧 Спам", fmt.Sprintf("report_spam_%s", shortCode)),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("❓ Другое", fmt.Sprintf("report_other_%s", shortCode)),
		),
	)
}

// ============== SmartLink Builder Keyboards ==============

// GetSmartLinkIOSKeyboard returns keyboard for iOS URL step
func GetSmartLinkIOSKeyboard() tgbotapi.InlineKeyboardMarkup {
	return tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("⏭️ Пропустить", "smartlink_skip_ios"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("❌ Отмена", "smartlink_cancel"),
		),
	)
}

// GetSmartLinkAndroidKeyboard returns keyboard for Android URL step
func GetSmartLinkAndroidKeyboard() tgbotapi.InlineKeyboardMarkup {
	return tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("⏭️ Пропустить", "smartlink_skip_android"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("❌ Отмена", "smartlink_cancel"),
		),
	)
}

// GetSmartLinkDefaultKeyboard returns keyboard for default URL step
func GetSmartLinkDefaultKeyboard() tgbotapi.InlineKeyboardMarkup {
	return tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("❌ Отмена", "smartlink_cancel"),
		),
	)
}

// GetSmartLinkConfirmKeyboard returns keyboard for confirmation step
func GetSmartLinkConfirmKeyboard() tgbotapi.InlineKeyboardMarkup {
	return tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("✅ Создать", "smartlink_confirm"),
			tgbotapi.NewInlineKeyboardButtonData("❌ Отмена", "smartlink_cancel"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("✏️ iOS", "smartlink_edit_ios"),
			tgbotapi.NewInlineKeyboardButtonData("✏️ Android", "smartlink_edit_android"),
			tgbotapi.NewInlineKeyboardButtonData("✏️ Default", "smartlink_edit_default"),
		),
	)
}

// ============== WebApp Keyboard ==============

// GetWebAppKeyboard returns keyboard with native WebApp button for detailed stats
func GetWebAppKeyboard(webAppURL string) WebAppKeyboardMarkup {
	return WebAppKeyboardMarkup{
		InlineKeyboard: [][]WebAppButton{
			{
				{Text: "📊 Открыть панель", WebApp: &WebAppInfo{URL: webAppURL}},
			},
		},
	}
}

// GetMyStatsKeyboard returns keyboard for /mystats with WebApp button
func GetMyStatsKeyboard(webAppURL string) WebAppKeyboardMarkup {
	return WebAppKeyboardMarkup{
		InlineKeyboard: [][]WebAppButton{
			{
				{Text: "📊 Подробная статистика", WebApp: &WebAppInfo{URL: webAppURL}},
			},
		},
	}
}
