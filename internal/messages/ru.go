package messages

// ============================================
// Error messages (user-facing, Russian)
// ============================================

// Validation errors
const (
	ErrInvalidURL       = "Неверный формат URL"
	ErrInvalidRequest   = "Неверный формат запроса"
	ErrMissingURL       = "URL обязателен"
	ErrURLTooLong       = "URL слишком длинный"
	ErrInvalidShortCode = "Неверный код ссылки"
)

// Safety errors
const (
	ErrURLUnsafe         = "URL небезопасен"
	ErrURLUnsafeMalware  = "URL небезопасен: вредоносный сайт"
	ErrURLUnsafePhishing = "URL небезопасен: фишинговый сайт"
	ErrURLUnsafeSocial   = "URL небезопасен: социальная инженерия"
)

// Authorization errors
const (
	ErrUnauthorized      = "Требуется авторизация"
	ErrAccessDenied      = "Нет доступа к этой ссылке"
	ErrUserBlocked       = "Ваш аккаунт заблокирован"
	ErrUserBlockedFull   = "Ваш аккаунт полностью заблокирован"
	ErrUserBlockedSoft   = "Вы не можете создавать новые ссылки"
	ErrLimitExceeded     = "Лимит ссылок исчерпан"
	ErrLimitExceededFmt  = "Лимит ссылок исчерпан (%d/%d)"
	ErrRateLimited       = "Слишком много запросов, попробуйте позже"
	ErrRateLimitedFmt    = "Слишком много запросов. Подождите %d сек"
)

// Link state errors
const (
	ErrLinkNotFound       = "Ссылка не найдена"
	ErrLinkDeleted        = "Ссылка удалена"
	ErrLinkExpired        = "Срок действия ссылки истёк"
	ErrLinkAlreadyDeleted = "Ссылка уже удалена"
	ErrLinkNotDeleted     = "Ссылка не была удалена"
	ErrLinkBlocked        = "Ссылка заблокирована"
)

// SmartLink errors
const (
	ErrSmartLinkInvalid = "Неверная конфигурация SmartLink"
	ErrSmartLinkIOSURL  = "Неверный iOS URL"
	ErrSmartLinkAndroid = "Неверный Android URL"
	ErrGeoInvalid       = "Неверный код страны"
	ErrGeoInvalidFmt    = "Неверный код страны: %s (должен быть 2 буквы)"
	ErrGeoURLInvalid    = "Неверный URL для %s"
)

// Server errors
const (
	ErrInternal           = "Внутренняя ошибка сервера"
	ErrDBError            = "Ошибка базы данных"
	ErrServiceUnavailable = "Сервис временно недоступен"
	ErrGenerationFailed   = "Не удалось сгенерировать код ссылки"
)

// ============================================
// Success messages
// ============================================

const (
	MsgLinkCreated  = "Ссылка создана"
	MsgLinkUpdated  = "Ссылка обновлена"
	MsgLinkDeleted  = "Ссылка удалена"
	MsgLinkRestored = "Ссылка восстановлена"
)

// ============================================
// Info messages
// ============================================

const (
	MsgCheckingSecurity = "Проверяю ссылку на безопасность..."
	MsgCreatingLink     = "Создаю короткую ссылку..."
)
