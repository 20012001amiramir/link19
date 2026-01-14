package apperror

import "fmt"

// AppError represents a typed application error
type AppError struct {
	Code    ErrorCode // Error code for programmatic handling
	Message string    // User-facing message (Russian)
	Cause   error     // Original error (for logging)
}

// Error implements the error interface
func (e *AppError) Error() string {
	return e.Message
}

// Unwrap returns the underlying error
func (e *AppError) Unwrap() error {
	return e.Cause
}

// New creates a new AppError with the given code and message
func New(code ErrorCode, message string) *AppError {
	return &AppError{
		Code:    code,
		Message: message,
	}
}

// Wrap creates a new AppError wrapping an existing error
func Wrap(code ErrorCode, message string, cause error) *AppError {
	return &AppError{
		Code:    code,
		Message: message,
		Cause:   cause,
	}
}

// Wrapf creates a new AppError with formatted message
func Wrapf(code ErrorCode, cause error, format string, args ...interface{}) *AppError {
	return &AppError{
		Code:    code,
		Message: fmt.Sprintf(format, args...),
		Cause:   cause,
	}
}

// ============================================
// Common error constructors
// ============================================

// NotFound creates a generic not found error
func NotFound(message string) *AppError {
	return &AppError{Code: CodeNotFound, Message: message}
}

// LinkNotFound creates a link not found error
func LinkNotFound() *AppError {
	return &AppError{Code: CodeLinkNotFound, Message: "Ссылка не найдена"}
}

// AccessDenied creates an access denied error
func AccessDenied() *AppError {
	return &AppError{Code: CodeAccessDenied, Message: "Нет доступа к этой ссылке"}
}

// PremiumRequired creates a premium subscription required error
func PremiumRequired(feature string) *AppError {
	msg := "Требуется Premium подписка"
	if feature != "" {
		msg = feature
	}
	return &AppError{Code: CodePremiumRequired, Message: msg}
}

// Unauthorized creates an unauthorized error
func Unauthorized() *AppError {
	return &AppError{Code: CodeUnauthorized, Message: "Требуется авторизация"}
}

// InvalidRequest creates an invalid request error
func InvalidRequest(detail string) *AppError {
	msg := "Неверный запрос"
	if detail != "" {
		msg += ": " + detail
	}
	return &AppError{Code: CodeInvalidRequest, Message: msg}
}

// URLInvalid creates an invalid URL error
func URLInvalid(detail string) *AppError {
	msg := "Неверный формат URL"
	if detail != "" {
		msg += ": " + detail
	}
	return &AppError{Code: CodeURLInvalid, Message: msg}
}

// URLUnsafe creates an unsafe URL error
func URLUnsafe(threat string) *AppError {
	msg := "URL небезопасен"
	if threat != "" {
		msg += ": " + threat
	}
	return &AppError{Code: CodeURLUnsafe, Message: msg}
}

// UserBlocked creates a user blocked error
func UserBlocked(reason string) *AppError {
	msg := "Ваш аккаунт заблокирован"
	if reason != "" {
		msg += ": " + reason
	}
	return &AppError{Code: CodeUserBlocked, Message: msg}
}

// UserBlockedSoft creates a soft block error (can't create, but existing work)
func UserBlockedSoft(reason string) *AppError {
	msg := "Вы не можете создавать новые ссылки"
	if reason != "" {
		msg += ": " + reason
	}
	return &AppError{Code: CodeUserBlocked, Message: msg}
}

// LimitExceeded creates a limit exceeded error
func LimitExceeded(used, limit int) *AppError {
	return &AppError{
		Code:    CodeLimitExceeded,
		Message: fmt.Sprintf("Лимит ссылок исчерпан (%d/%d)", used, limit),
	}
}

// RateLimited creates a rate limited error
func RateLimited() *AppError {
	return &AppError{Code: CodeRateLimited, Message: "Слишком много запросов, попробуйте позже"}
}

// LinkDeleted creates a link deleted error
func LinkDeleted() *AppError {
	return &AppError{Code: CodeLinkDeleted, Message: "Ссылка удалена"}
}

// LinkExpired creates a link expired error
func LinkExpired() *AppError {
	return &AppError{Code: CodeLinkExpired, Message: "Срок действия ссылки истёк"}
}

// AlreadyDeleted creates an already deleted error
func AlreadyDeleted() *AppError {
	return &AppError{Code: CodeAlreadyDeleted, Message: "Ссылка уже удалена"}
}

// NotDeleted creates a not deleted error (for restore)
func NotDeleted() *AppError {
	return &AppError{Code: CodeNotDeleted, Message: "Ссылка не была удалена"}
}

// Internal creates an internal error
func Internal(cause error) *AppError {
	return &AppError{
		Code:    CodeInternal,
		Message: "Внутренняя ошибка сервера",
		Cause:   cause,
	}
}

// DBError creates a database error
func DBError(cause error) *AppError {
	return &AppError{
		Code:    CodeDBError,
		Message: "Ошибка базы данных",
		Cause:   cause,
	}
}

// ServiceUnavailable creates a service unavailable error
func ServiceUnavailable() *AppError {
	return &AppError{Code: CodeServiceUnavailable, Message: "Сервис временно недоступен"}
}

// SmartLinkInvalid creates a smart link config error
func SmartLinkInvalid(detail string) *AppError {
	msg := "Неверная конфигурация SmartLink"
	if detail != "" {
		msg += ": " + detail
	}
	return &AppError{Code: CodeSmartLinkInvalid, Message: msg}
}

// GeoInvalid creates a geo-targeting error
func GeoInvalid(countryCode string) *AppError {
	return &AppError{
		Code:    CodeGeoInvalid,
		Message: fmt.Sprintf("Неверный код страны: %s (должен быть 2 буквы)", countryCode),
	}
}

// GenerationFailed creates a code generation error
func GenerationFailed() *AppError {
	return &AppError{
		Code:    CodeGenerationFailed,
		Message: "Не удалось сгенерировать код ссылки",
	}
}

// ============================================
// Helper functions
// ============================================

// GetCode extracts error code from any error
func GetCode(err error) ErrorCode {
	if appErr, ok := err.(*AppError); ok {
		return appErr.Code
	}
	return CodeInternal
}

// IsAppError checks if error is an AppError
func IsAppError(err error) bool {
	_, ok := err.(*AppError)
	return ok
}

// AsAppError converts error to AppError (or wraps it)
func AsAppError(err error) *AppError {
	if appErr, ok := err.(*AppError); ok {
		return appErr
	}
	return Internal(err)
}
