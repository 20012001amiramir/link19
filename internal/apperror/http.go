package apperror

import "net/http"

// HTTPStatus returns the HTTP status code for this error code
func (c ErrorCode) HTTPStatus() int {
	switch c {
	// 400 Bad Request - validation errors
	case CodeURLInvalid, CodeInvalidRequest, CodeSmartLinkInvalid,
		CodeGeoInvalid, CodeNotDeleted:
		return http.StatusBadRequest

	// 401 Unauthorized
	case CodeUnauthorized:
		return http.StatusUnauthorized

	// 403 Forbidden - access/safety errors
	case CodeAccessDenied, CodeUserBlocked, CodeLimitExceeded, CodeURLUnsafe, CodePremiumRequired:
		return http.StatusForbidden

	// 404 Not Found
	case CodeNotFound, CodeLinkNotFound:
		return http.StatusNotFound

	// 410 Gone - deleted/expired resources
	case CodeLinkDeleted, CodeAlreadyDeleted, CodeLinkExpired:
		return http.StatusGone

	// 429 Too Many Requests
	case CodeRateLimited:
		return http.StatusTooManyRequests

	// 503 Service Unavailable
	case CodeServiceUnavailable:
		return http.StatusServiceUnavailable

	// 500 Internal Server Error - default for server errors
	case CodeDBError, CodeGenerationFailed, CodeInternal:
		return http.StatusInternalServerError

	// Default to 500
	default:
		return http.StatusInternalServerError
	}
}

// IsClientError returns true if this is a 4xx error
func (c ErrorCode) IsClientError() bool {
	status := c.HTTPStatus()
	return status >= 400 && status < 500
}

// IsServerError returns true if this is a 5xx error
func (c ErrorCode) IsServerError() bool {
	return c.HTTPStatus() >= 500
}
