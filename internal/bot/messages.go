package bot

import (
	"fmt"
	"time"

	"redirectpro/internal/storage"
)

// Message templates for bot responses
const (
	// MsgWelcomeShort - new ultra-short welcome message for AAA UX
	MsgWelcomeShort = `Кинь ссылку — сделаю короткую.
Можно с QR, статистикой и Smart-редиректом.`

	// MsgWelcome - legacy welcome message (for returning users with stats)
	MsgWelcome = `👋 Привет! Я Link19 — твой сервис вечных ссылок!

🚀 Просто отправь мне любую ссылку, и я сделаю её короткой.

💎 Твой статус: %s
📊 Ссылок создано: %d / 3
👆 Собрано кликов: %d

⏰ На бесплатном тарифе ссылки живут 48 часов.
   Premium-ссылки хранятся вечно!

💡 Попробуй Premium за 1₽ первый месяц → /pay`

	MsgHelp = `📖 <b>Помощь Link19</b>

Просто отправь ссылку в чат — я её сокращу автоматически!

<b>📋 Основные команды:</b>
/start — Начать работу
/help — Эта справка
/mylinks — Список твоих ссылок
/mystats — Статистика + WebApp панель
/stats &lt;код&gt; — Статистика конкретной ссылки

<b>🎯 Создание ссылок:</b>
/shorten &lt;url&gt; — Сократить ссылку
/smartlink — Создать Smart-ссылку (iOS/Android)

<b>💎 Premium:</b>
/pay — Купить Premium (19₽/мес)
/subscribe — Проверить подписку

<b>⚠️ Другое:</b>
/report &lt;код&gt; — Пожаловаться на ссылку

<b>Premium возможности:</b>
• Безлимит ссылок
• Ссылки живут вечно
• Smart-редирект по платформе
• Мгновенный редирект (без задержки)
• Детальная аналитика в WebApp`

	MsgLinkCreated = `✅ Короткая ссылка создана!

🔗 Короткая: %s
🌐 Оригинал: %s

📊 Статистика: /stats %s`

	MsgLinkNotFound = `Не нашёл такую ссылку 🔍

Проверьте код или посмотрите свои ссылки: /mylinks`

	MsgInvalidURL = `Хм, это не похоже на ссылку 🤔

Отправьте URL начиная с http:// или https://
Например: https://example.com`

	MsgSubscriptionFree = `🆓 Бесплатный тариф

📦 Лимиты:
• Ссылок: %d из %d
• Ссылки живут 48 часов

💎 Premium — безлимит за Stars:
• Безлимит ссылок
• Ссылки живут вечно
• Smart Links (разные URL для iOS/Android)
• Детальная аналитика

Команда: /pay`

	MsgSubscriptionActive = `💎 Premium подписка активна

Действует до: %s

Возможности:
✅ Безлимитные ссылки
✅ Безлимитные клики
✅ Вечное хранение
✅ Smart Links
✅ Детальная аналитика

Спасибо за поддержку! 🙏`

	MsgLimitReached = `📊 Использовано %d из %d бесплатных ссылок

Хотите больше? Premium даёт безлимит, вечное хранение и QR-коды за 19₽/мес.`

	MsgNoLinks = `📭 У вас пока нет ссылок.

Создайте первую ссылку:
/shorten https://example.com

Или просто отправьте ссылку в чат!`

	MsgDeleteConfirm = `⚠️ <b>Удалить ссылку?</b>

🔗 %s
📊 %s

👆 Переходов: %d

<i>Это действие необратимо.</i>`

	MsgLinkDeleted = `✅ <b>Ссылка удалена</b>`

	MsgLinkNotFoundOrNoAccess = `❌ Ссылка не найдена или у вас нет доступа к ней.`

	MsgDeleteError = `❌ Ошибка при удалении ссылки. Попробуйте позже.`

	MsgSubscriptionLifetime = `💎 <b>Lifetime Premium</b>

♾️ <b>Вечная подписка активна!</b>

Возможности:
✅ Безлимитные ссылки
✅ Безлимитные клики
✅ Вечное хранение
✅ Smart Links
✅ Детальная аналитика

Спасибо за поддержку! 🙏`
)

// FormatWelcome formats welcome message
func FormatWelcome(user *storage.User, linkCount, clickCount int) string {
	subText := FormatSubscriptionStatus(user)
	return fmt.Sprintf(MsgWelcome, subText, linkCount, clickCount)
}

// FormatLinkCreated formats link created message
func FormatLinkCreated(shortURL, longURL, shortCode string) string {
	return fmt.Sprintf(MsgLinkCreated, shortURL, longURL, shortCode)
}

// FormatSubscriptionFree formats free subscription info
func FormatSubscriptionFree(currentLinks, maxLinks int) string {
	return fmt.Sprintf(MsgSubscriptionFree, currentLinks, maxLinks)
}

// FormatSubscriptionActive formats active subscription info
func FormatSubscriptionActive(until time.Time) string {
	return fmt.Sprintf(MsgSubscriptionActive, until.Format("02.01.2006"))
}

// FormatLimitReached formats limit reached message
func FormatLimitReached(currentLinks, maxLinks int) string {
	return fmt.Sprintf(MsgLimitReached, currentLinks, maxLinks)
}

// FormatStats formats link statistics
func FormatStats(shortCode, longURL string, totalClicks int, clicksByDate []string) string {
	msg := fmt.Sprintf(`📊 Статистика ссылки

🔗 Код: %s
🌐 URL: %s
👆 Всего кликов: %d

`, shortCode, longURL, totalClicks)

	if len(clicksByDate) > 0 {
		msg += "📈 По дням (последние 7):\n"
		for _, line := range clicksByDate {
			msg += line + "\n"
		}
	}

	return msg
}

// FormatMyStats formats user's total statistics
func FormatMyStats(totalLinks, totalClicks int) string {
	return fmt.Sprintf(`📊 Ваша статистика

🔗 Всего ссылок: %d
👆 Всего кликов: %d

Посмотреть все ссылки: /mylinks`, totalLinks, totalClicks)
}

// FormatLinksList formats list of user's links
func FormatLinksList(links []string) string {
	if len(links) == 0 {
		return MsgNoLinks
	}

	msg := "📋 Ваши ссылки:\n\n"
	for i, link := range links {
		msg += fmt.Sprintf("%d. %s\n", i+1, link)
	}

	msg += "\n💡 Для статистики: /stats [код]"
	return msg
}

// FormatDeleteConfirmation formats delete confirmation message
func FormatDeleteConfirmation(shortURL, longURL string, clicks int) string {
	// Truncate long URL
	displayURL := longURL
	if len(longURL) > 60 {
		displayURL = longURL[:57] + "..."
	}

	return fmt.Sprintf(MsgDeleteConfirm, shortURL, displayURL, clicks)
}

// FormatDuration formats duration as "Xд Xч" or "Xч Xм"
func FormatDuration(d time.Duration) string {
	if d < 0 {
		return "истекла"
	}
	hours := int(d.Hours())
	minutes := int(d.Minutes()) % 60

	if hours >= 24 {
		days := hours / 24
		hours = hours % 24
		return fmt.Sprintf("%dд %dч", days, hours)
	}
	return fmt.Sprintf("%dч %dм", hours, minutes)
}

// FormatSubscriptionStatus returns subscription display string
func FormatSubscriptionStatus(user *storage.User) string {
	if user == nil || !user.IsSubscribed() {
		return "🆓 Бесплатный"
	}
	if user.SubscriptionUntil.Year() > 2090 || user.SubscriptionType == "lifetime" {
		return "♾️ Lifetime Premium"
	}
	return fmt.Sprintf("💎 Premium (до %s)", user.SubscriptionUntil.Format("02.01.2006"))
}

// FormatLinkStatus returns link status with expiration/block info
func FormatLinkStatus(link *storage.Link) string {
	if link.IsBlocked {
		return "⛔️ Заблокировано"
	}
	if link.IsExpired() {
		return "❌ Истекла"
	}
	if link.ExpiresAt != nil {
		remaining := link.TimeUntilExpiry()
		icon := "⏰"
		if remaining < 6*time.Hour {
			icon = "⚠️"
		}
		return fmt.Sprintf("%s %s", icon, FormatDuration(remaining))
	}
	return "✅ Активна"
}

// ============== SmartLink Builder Messages ==============

const (
	MsgSmartLinkStart = `🎯 <b>Создание SmartLink</b>

SmartLink — одна ссылка для всех платформ:
• iOS → App Store
• Android → Google Play
• Остальные → ваш сайт

📱 <b>Шаг 1/3:</b> Введите ссылку для iOS

Или нажмите "Пропустить", если iOS не нужен.`

	MsgSmartLinkAndroid = `🎯 <b>Создание SmartLink</b>

📱 iOS: %s

🤖 <b>Шаг 2/3:</b> Введите ссылку для Android

Или нажмите "Пропустить", если Android не нужен.`

	MsgSmartLinkDefault = `🎯 <b>Создание SmartLink</b>

📱 iOS: %s
🤖 Android: %s

🌐 <b>Шаг 3/3:</b> Введите ссылку по умолчанию

Эта ссылка обязательна — для всех остальных устройств.`

	MsgSmartLinkPreview = `📋 <b>Превью SmartLink</b>

📱 iOS: %s
🤖 Android: %s
🌐 Другие: %s

Всё верно?`

	MsgSmartLinkCancelled = `❌ Создание SmartLink отменено.`

	MsgSmartLinkPremiumRequired = `💎 <b>SmartLink — Premium функция</b>

SmartLinks доступны только для Premium подписчиков.

Что даёт SmartLink:
• Разные URL для iOS и Android
• Автоопределение устройства
• Детальная аналитика по платформам

🎁 Попробуйте Premium за 1₽ первый месяц!`
)

// FormatSmartLinkAndroid formats the Android step message
func FormatSmartLinkAndroid(iosURL string) string {
	ios := iosURL
	if ios == "" {
		ios = "пропущено"
	}
	return fmt.Sprintf(MsgSmartLinkAndroid, ios)
}

// FormatSmartLinkDefault formats the default URL step message
func FormatSmartLinkDefault(iosURL, androidURL string) string {
	ios := iosURL
	if ios == "" {
		ios = "пропущено"
	}
	android := androidURL
	if android == "" {
		android = "пропущено"
	}
	return fmt.Sprintf(MsgSmartLinkDefault, ios, android)
}

// FormatSmartLinkPreview formats the SmartLink preview message
func FormatSmartLinkPreview(iosURL, androidURL, defaultURL string) string {
	ios := iosURL
	if ios == "" {
		ios = "—"
	}
	android := androidURL
	if android == "" {
		android = "—"
	}
	return fmt.Sprintf(MsgSmartLinkPreview, ios, android, defaultURL)
}
