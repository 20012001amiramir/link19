package apperror

// ErrorCode represents application error codes
type ErrorCode string

const (
	// Validation errors (400 Bad Request)
	CodeURLInvalid       ErrorCode = "URL_INVALID"
	CodeInvalidRequest   ErrorCode = "INVALID_REQUEST"
	CodeSmartLinkInvalid ErrorCode = "SMART_LINK_INVALID"
	CodeGeoInvalid       ErrorCode = "GEO_INVALID"
	CodeNotDeleted       ErrorCode = "NOT_DELETED"

	// Safety errors (403 Forbidden)
	CodeURLUnsafe ErrorCode = "URL_UNSAFE"

	// Auth/Access errors (401, 403)
	CodeUnauthorized    ErrorCode = "UNAUTHORIZED"
	CodeAccessDenied    ErrorCode = "ACCESS_DENIED"
	CodeUserBlocked     ErrorCode = "USER_BLOCKED"
	CodeLimitExceeded   ErrorCode = "LIMIT_EXCEEDED"
	CodePremiumRequired ErrorCode = "PREMIUM_REQUIRED"

	// Rate limiting (429)
	CodeRateLimited ErrorCode = "RATE_LIMITED"

	// Not found errors (404)
	CodeNotFound     ErrorCode = "NOT_FOUND"
	CodeLinkNotFound ErrorCode = "LINK_NOT_FOUND"

	// State errors (410 Gone)
	CodeLinkDeleted    ErrorCode = "LINK_DELETED"
	CodeLinkExpired    ErrorCode = "LINK_EXPIRED"
	CodeAlreadyDeleted ErrorCode = "ALREADY_DELETED"

	// Server errors (500, 503)
	CodeDBError            ErrorCode = "DB_ERROR"
	CodeGenerationFailed   ErrorCode = "GENERATION_FAILED"
	CodeServiceUnavailable ErrorCode = "SERVICE_UNAVAILABLE"
	CodeInternal           ErrorCode = "INTERNAL_ERROR"
)
