package response

import (
	"encoding/json"
	"net/http"

	"redirectpro/internal/apperror"
)

// APIResponse represents the unified API response format
type APIResponse struct {
	Success bool        `json:"success"`
	Data    interface{} `json:"data,omitempty"`
	Error   *ErrorInfo  `json:"error,omitempty"`
}

// ErrorInfo represents error information in API response
type ErrorInfo struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// JSON sends a JSON response with the given status code
func JSON(w http.ResponseWriter, status int, data interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(APIResponse{
		Success: true,
		Data:    data,
	})
}

// Success sends a successful JSON response (200 OK)
func Success(w http.ResponseWriter, data interface{}) {
	JSON(w, http.StatusOK, data)
}

// Created sends a successful JSON response (201 Created)
func Created(w http.ResponseWriter, data interface{}) {
	JSON(w, http.StatusCreated, data)
}

// NoContent sends a 204 No Content response
func NoContent(w http.ResponseWriter) {
	w.WriteHeader(http.StatusNoContent)
}

// Error sends an error response in the unified format
func Error(w http.ResponseWriter, err error) {
	appErr := apperror.AsAppError(err)
	status := appErr.Code.HTTPStatus()

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(APIResponse{
		Success: false,
		Error: &ErrorInfo{
			Code:    string(appErr.Code),
			Message: appErr.Message,
		},
	})
}

// ErrorWithStatus sends an error with explicit status code
func ErrorWithStatus(w http.ResponseWriter, err error, status int) {
	appErr := apperror.AsAppError(err)

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(APIResponse{
		Success: false,
		Error: &ErrorInfo{
			Code:    string(appErr.Code),
			Message: appErr.Message,
		},
	})
}

// SimpleError sends a simple error with code and message
func SimpleError(w http.ResponseWriter, code apperror.ErrorCode, message string) {
	status := code.HTTPStatus()

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(APIResponse{
		Success: false,
		Error: &ErrorInfo{
			Code:    string(code),
			Message: message,
		},
	})
}

// ============================================
// Backward compatibility helpers
// ============================================

// PlainError sends a plain text error (for backward compatibility with bot)
// Use this only when JSON is not expected by the client
func PlainError(w http.ResponseWriter, message string, status int) {
	http.Error(w, message, status)
}

// PlainErrorFromAppError extracts message and status from AppError
// for backward compatibility with plain text clients
func PlainErrorFromAppError(w http.ResponseWriter, err error) {
	appErr := apperror.AsAppError(err)
	http.Error(w, appErr.Message, appErr.Code.HTTPStatus())
}
