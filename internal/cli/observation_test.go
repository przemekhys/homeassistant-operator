package cli

import (
	"context"
	"errors"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestClassifyError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want Availability
	}{
		{name: "nil", err: nil, want: AvailabilityAvailable},
		{name: "not found", err: apierrors.NewNotFound(schema.GroupResource{Resource: "pods"}, "home"), want: AvailabilityNotObserved},
		{name: "forbidden", err: apierrors.NewForbidden(schema.GroupResource{Resource: "pods"}, "home", errors.New("denied")), want: AvailabilityForbidden},
		{name: "deadline", err: context.DeadlineExceeded, want: AvailabilityConnectionError},
		{name: "other", err: errors.New("upstream unavailable"), want: AvailabilityConnectionError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, _ := ClassifyError(tt.err)
			if got != tt.want {
				t.Fatalf("availability = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSanitizeMessageRedactsCredentials(t *testing.T) {
	raw := "request failed: Bearer abc.def token=supersecret password: hunter2 https://user:pass@example.test/path"
	got := SanitizeMessage(raw)
	for _, leak := range []string{"abc.def", "supersecret", "hunter2", "user:pass"} {
		if strings.Contains(got, leak) {
			t.Fatalf("sanitized output leaks %q: %s", leak, got)
		}
	}
	if !strings.Contains(got, "[REDACTED]") {
		t.Fatalf("expected redaction marker: %s", got)
	}
}

func TestSanitizeMessageRedactsQuotedKeysAndValues(t *testing.T) {
	raw := `upstream returned {"password": "hunter two", "api_key": "abc\"def ghi", "token": "single-token"} and password='spaced value' secret: "quoted value"`
	got := SanitizeMessage(raw)
	for _, leak := range []string{"hunter two", "abc", "def ghi", "single-token", "spaced value", "quoted value"} {
		if strings.Contains(got, leak) {
			t.Fatalf("sanitized output leaks %q: %s", leak, got)
		}
	}
	if strings.Count(got, "[REDACTED]") < 5 {
		t.Fatalf("expected every credential value to be redacted: %s", got)
	}
}

func TestFreshnessFor(t *testing.T) {
	tests := []struct {
		name                 string
		generation, observed int64
		want                 Freshness
	}{
		{"current", 2, 2, FreshnessCurrent},
		{"stale", 2, 1, FreshnessStale},
		{"missing", 2, 0, FreshnessUnknown},
		{"zero generation observed", 0, 2, FreshnessCurrent},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := FreshnessFor(tt.generation, tt.observed); got != tt.want {
				t.Fatalf("freshness = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestConditionFreshness(t *testing.T) {
	condition := &metav1.Condition{ObservedGeneration: 1}
	if got := conditionFreshness(condition, 2); got != FreshnessStale {
		t.Fatalf("got %q", got)
	}
	if got := conditionFreshness(nil, 2); got != FreshnessUnknown {
		t.Fatalf("got %q", got)
	}
	if got := conditionFreshness(&metav1.Condition{ObservedGeneration: 2}, 2); got != FreshnessCurrent {
		t.Fatalf("got %q", got)
	}
}
