package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type Freshness string

const (
	FreshnessCurrent Freshness = "current"
	FreshnessStale   Freshness = "stale"
	FreshnessUnknown Freshness = "unknown"
)

type Availability string

const (
	AvailabilityAvailable       Availability = "available"
	AvailabilityNotObserved     Availability = "not-observed"
	AvailabilityForbidden       Availability = "forbidden"
	AvailabilityConnectionError Availability = "connection-error"
	AvailabilityUnknown         Availability = "unknown"
)

// Observation is a non-durable projection of one read from Kubernetes or the operator.
type Observation struct {
	Category     string       `json:"category,omitempty"`
	Source       string       `json:"source,omitempty"`
	Value        string       `json:"value,omitempty"`
	ObservedAt   *metav1.Time `json:"observedAt,omitempty"`
	Freshness    Freshness    `json:"freshness"`
	Availability Availability `json:"availability"`
	Reason       string       `json:"reason,omitempty"`
}

var (
	credentialAssignment = regexp.MustCompile(`(?i)['"]?\b(token|password|passwd|secret|api[_-]?key|key|authorization)\b['"]?(\s*[:=]\s*)("(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|[^\s,;}]+)`)
	bearerToken          = regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/=-]+`)
	urlUserInfo          = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://)[^/@\s]+@`)
)

// SanitizeMessage makes an error safe to include in command output. It removes
// common credential assignments, bearer tokens and URL userinfo.
func SanitizeMessage(message string) string {
	message = bearerToken.ReplaceAllString(message, "Bearer [REDACTED]")
	message = urlUserInfo.ReplaceAllString(message, "$1[REDACTED]@")
	message = credentialAssignment.ReplaceAllString(message, "${1}${2}[REDACTED]")
	message = strings.Join(strings.Fields(message), " ")
	if len(message) > 500 {
		message = message[:500] + "..."
	}
	return message
}

// ClassifyError maps a read error to an availability state without treating
// an absent observation as a confirmed failure or success.
func ClassifyError(err error) (Availability, string) {
	if err == nil {
		return AvailabilityAvailable, ""
	}
	switch {
	case apierrors.IsNotFound(err):
		return AvailabilityNotObserved, "not found"
	case apierrors.IsForbidden(err), apierrors.IsUnauthorized(err):
		return AvailabilityForbidden, "access denied"
	case apierrors.IsTimeout(err), apierrors.IsServerTimeout(err), errors.Is(err, context.DeadlineExceeded):
		return AvailabilityConnectionError, "request timed out"
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return AvailabilityConnectionError, "request timed out"
	}
	if errors.Is(err, context.Canceled) {
		return AvailabilityConnectionError, "request cancelled"
	}
	// Server/transport errors are connection-class evidence, not proof that
	// the observed application itself failed.
	return AvailabilityConnectionError, SanitizeMessage(err.Error())
}

// FreshnessFor compares a resource generation with the generation recorded in
// an observation. Without an observation, or with a missing observed
// generation, the result is unknown rather than current.
func FreshnessFor(generation, observedGeneration int64) Freshness {
	if observedGeneration <= 0 {
		return FreshnessUnknown
	}
	if generation > 0 && observedGeneration != generation {
		return FreshnessStale
	}
	return FreshnessCurrent
}

func conditionFreshness(condition *metav1.Condition, generation int64) Freshness {
	if condition == nil {
		return FreshnessUnknown
	}
	if condition.ObservedGeneration > 0 && generation > 0 && condition.ObservedGeneration != generation {
		return FreshnessStale
	}
	return FreshnessCurrent
}

func errorObservation(category, source string, err error) Observation {
	availability, reason := ClassifyError(err)
	return Observation{
		Category:     category,
		Source:       source,
		Availability: availability,
		Freshness:    FreshnessUnknown,
		Reason:       fmt.Sprintf("could not read %s: %s", source, reason),
	}
}

func findCondition(conditions []metav1.Condition, conditionType string) *metav1.Condition {
	for i := range conditions {
		if conditions[i].Type == conditionType {
			return &conditions[i]
		}
	}
	return nil
}
