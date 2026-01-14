package middleware

import (
	"net/http"

	"redirectpro/internal/apperror"
	"redirectpro/internal/response"
	"redirectpro/pkg/logger"
)

// ErrorHandler handles errors from handlers uniformly
type ErrorHandler struct {
	logger *logger.Logger
}

// NewErrorHandler creates a new error handler
func NewErrorHandler(log *logger.Logger) *ErrorHandler {
	return &ErrorHandler{logger: log}
}

// HandlerFunc is a handler function that can return an error
type HandlerFunc func(w http.ResponseWriter, r *http.Request) error

// Wrap wraps a HandlerFunc and handles errors automatically
func (eh *ErrorHandler) Wrap(fn HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := fn(w, r); err != nil {
			eh.handleError(w, r, err)
		}
	}
}

// handleError processes the error and sends appropriate response
func (eh *ErrorHandler) handleError(w http.ResponseWriter, r *http.Request, err error) {
	appErr := apperror.AsAppError(err)

	// Log server errors
	if appErr.Code.IsServerError() {
		eh.logger.Error("[%s %s] %s: %v (cause: %v)",
			r.Method, r.URL.Path, appErr.Code, appErr.Message, appErr.Cause)
	}

	response.Error(w, appErr)
}

// Recovery is a middleware that recovers from panics
func (eh *ErrorHandler) Recovery(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if err := recover(); err != nil {
				eh.logger.Error("[PANIC] %s %s: %v", r.Method, r.URL.Path, err)
				response.Error(w, apperror.Internal(nil))
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// WrapWithLogger wraps a handler with logging of errors
func WrapWithLogger(log *logger.Logger, fn HandlerFunc) http.HandlerFunc {
	eh := NewErrorHandler(log)
	return eh.Wrap(fn)
}
