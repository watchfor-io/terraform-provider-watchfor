package client

import (
	"errors"
	"fmt"
	"net/http"
	"time"
)

// Error codes returned in the API error envelope ({"error":{"code","message"}}).
const (
	CodeUnauthorized   = "unauthorized"
	CodeForbidden      = "forbidden"
	CodeNotFound       = "not_found"
	CodeInvalidRequest = "invalid_request"
	CodeRateLimited    = "rate_limited"
	CodeConflict       = "conflict"
	CodeInternalError  = "internal_error"
)

// APIError is a non-2xx response from the WatchFor API.
//
// Message is the API's human-readable text and is safe to show to the user:
// the API never echoes credentials in error messages.
type APIError struct {
	// StatusCode is the HTTP status of the response.
	StatusCode int
	// Code is the machine-readable error code from the envelope. It is empty
	// when the response body was not a WatchFor error envelope (for example a
	// proxy error page).
	Code string
	// Message is the API's description of the problem.
	Message string
	// Method and Path identify the request (path only, never the query string).
	Method string
	Path   string
	// RetryAfter is the server's Retry-After hint, when it sent one.
	RetryAfter time.Duration
	// NextAllowedAt is set on a 429 that refuses an operation over a budget
	// of the plan (immediate checks per monitor per hour), not over the
	// API's request rate limit: when the next one is allowed (RFC 3339).
	NextAllowedAt string
}

func (e *APIError) Error() string {
	code := e.Code
	if code == "" {
		code = http.StatusText(e.StatusCode)
	}
	return fmt.Sprintf("%s %s: %d %s: %s", e.Method, e.Path, e.StatusCode, code, e.Message)
}

// ReadOnlyKeyError is returned, before any request is sent, when a write is
// attempted with a credential whose scope is "read".
type ReadOnlyKeyError struct {
	Method string
	Path   string
}

func (e *ReadOnlyKeyError) Error() string {
	return fmt.Sprintf("%s %s: the API key has the read scope; this operation needs a key with the write scope", e.Method, e.Path)
}

// IsNotFound reports whether err is an API 404.
func IsNotFound(err error) bool {
	return hasStatus(err, http.StatusNotFound)
}

// IsConflict reports whether err is an API 409.
func IsConflict(err error) bool {
	return hasStatus(err, http.StatusConflict)
}

// IsUnauthorized reports whether err is an API 401.
func IsUnauthorized(err error) bool {
	return hasStatus(err, http.StatusUnauthorized)
}

// IsForbidden reports whether err is an API 403.
func IsForbidden(err error) bool {
	return hasStatus(err, http.StatusForbidden)
}

// IsReadOnlyKey reports whether err is a ReadOnlyKeyError.
func IsReadOnlyKey(err error) bool {
	var ro *ReadOnlyKeyError
	return errors.As(err, &ro)
}

func hasStatus(err error, status int) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == status
}
