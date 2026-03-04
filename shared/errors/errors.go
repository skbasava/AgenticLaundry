package errors

import (
	"errors"
	"fmt"
	"net/http"
)

// AppError is the canonical error type for all LaundryOS services.
// It carries an HTTP status, machine-readable code, and human-readable detail.
type AppError struct {
	Code       string            // machine-readable: "ORDER_NOT_FOUND"
	Message    string            // human-readable: "Order not found"
	StatusCode int               // HTTP status to return
	Fields     map[string]string // per-field validation errors
	Cause      error             // wrapped original error
}

func (e *AppError) Error() string {
	if e.Cause != nil {
		return fmt.Sprintf("[%s] %s: %v", e.Code, e.Message, e.Cause)
	}
	return fmt.Sprintf("[%s] %s", e.Code, e.Message)
}

func (e *AppError) Unwrap() error { return e.Cause }

// Constructors

func NotFound(resource, id string) *AppError {
	return &AppError{
		Code:       fmt.Sprintf("%s_NOT_FOUND", resource),
		Message:    fmt.Sprintf("%s with id %q not found", resource, id),
		StatusCode: http.StatusNotFound,
	}
}

func Unauthorized(msg string) *AppError {
	return &AppError{Code: "UNAUTHORIZED", Message: msg, StatusCode: http.StatusUnauthorized}
}

func Forbidden(msg string) *AppError {
	return &AppError{Code: "FORBIDDEN", Message: msg, StatusCode: http.StatusForbidden}
}

func Conflict(code, msg string) *AppError {
	return &AppError{Code: code, Message: msg, StatusCode: http.StatusConflict}
}

func Validation(fields map[string]string) *AppError {
	return &AppError{
		Code:       "VALIDATION_ERROR",
		Message:    "request validation failed",
		StatusCode: http.StatusUnprocessableEntity,
		Fields:     fields,
	}
}

func Internal(msg string, cause error) *AppError {
	return &AppError{
		Code:       "INTERNAL_ERROR",
		Message:    msg,
		StatusCode: http.StatusInternalServerError,
		Cause:      cause,
	}
}

func InvalidTransition(from, to string) *AppError {
	return &AppError{
		Code:       "INVALID_STATUS_TRANSITION",
		Message:    fmt.Sprintf("cannot transition from %q to %q", from, to),
		StatusCode: http.StatusUnprocessableEntity,
	}
}

// Is allows errors.Is to work on AppError by code comparison.
func Is(err error, code string) bool {
	var ae *AppError
	if errors.As(err, &ae) {
		return ae.Code == code
	}
	return false
}

// AsAppError extracts *AppError from any error, returning a generic 500 if not found.
func AsAppError(err error) *AppError {
	var ae *AppError
	if errors.As(err, &ae) {
		return ae
	}
	return Internal("unexpected error", err)
}
