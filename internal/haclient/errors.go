package haclient

import (
	"errors"
	"fmt"
	"net/http"
)

func ipBannedError() *Error {
	return &Error{Type: ErrorTypeBanned, Message: "operator IP banned by Home Assistant", StatusCode: http.StatusForbidden}
}

// ErrorType represents different error categories
type ErrorType string

const (
	ErrorTypeNotReady        ErrorType = "NotReady"        // HA not responding
	ErrorTypeOnboardingDone  ErrorType = "OnboardingDone"  // Already completed
	ErrorTypeHTTP            ErrorType = "HTTP"            // HTTP error
	ErrorTypeInvalidResponse ErrorType = "InvalidResponse" // Parse error
	ErrorTypeAuth            ErrorType = "Auth"            // Authentication error
	ErrorTypeLoginNoUser     ErrorType = "LoginNoUser"     // Login flow returned type=form (no user exists yet)
	ErrorTypeBanned          ErrorType = "Banned"          // Operator IP banned by HA ip_bans.yaml
	// ErrorTypeOutcomeUnknown means a destructive or creating request may have reached HA but
	// its final result was not observed. Callers must not retry it automatically.
	ErrorTypeOutcomeUnknown ErrorType = "OutcomeUnknown"
)

// Error represents a Home Assistant API error
type Error struct {
	Type ErrorType
	// Code is the safe machine-readable error code returned by Home Assistant.
	// It deliberately excludes the server-provided message, which can contain
	// sensitive backup configuration details.
	Code       string
	Message    string
	StatusCode int
	Err        error
	// InvalidConfiguration marks a configuration validation failure parsed from
	// a successful check_config response. It is a permanent rejection, not a
	// transient transport error.
	InvalidConfiguration bool
}

func (e *Error) Error() string {
	// The wrapped transport or decoder error can include an endpoint or a
	// server-provided payload. Keep it available through Unwrap for callers
	// that need classification, but never render it into logs, Events, or status.
	return fmt.Sprintf("%s: %s", e.Type, e.Message)
}

func (e *Error) Unwrap() error {
	return e.Err
}

// IsNotReady returns true if error is NotReady type
func IsNotReady(err error) bool {
	if haErr, ok := err.(*Error); ok {
		return haErr.Type == ErrorTypeNotReady
	}
	return false
}

// IsOutcomeUnknown returns true if the request may have taken effect in HA
// although no usable answer was received.
func IsOutcomeUnknown(err error) bool {
	var haErr *Error
	return errors.As(err, &haErr) && haErr.Type == ErrorTypeOutcomeUnknown
}

// IsOnboardingDone returns true if onboarding already completed
func IsOnboardingDone(err error) bool {
	if haErr, ok := err.(*Error); ok {
		return haErr.Type == ErrorTypeOnboardingDone
	}
	return false
}

// IsBanned returns true if the operator's IP has been banned by HA
func IsBanned(err error) bool {
	if haErr, ok := err.(*Error); ok {
		return haErr.Type == ErrorTypeBanned
	}
	return false
}

// IsLoginNoUser returns true if login failed because no user exists in HA yet
// (login flow returned type=form instead of type=create_entry).
// This indicates onboarding was not actually completed — HA startup may have
// returned a transient 404 from /api/onboarding before routes were registered.
func IsLoginNoUser(err error) bool {
	if haErr, ok := err.(*Error); ok {
		return haErr.Type == ErrorTypeLoginNoUser
	}
	return false
}
