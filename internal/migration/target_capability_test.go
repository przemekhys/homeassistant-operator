package migration

import (
	"context"
	"errors"
	"testing"
)

type fakeTargetVersionReader struct {
	version    string
	err        error
	routeErr   error
	routeCalls int
}

func (r *fakeTargetVersionReader) MigrationOnboardingCoreVersion(context.Context) (string, error) {
	if r.err != nil {
		return "", r.err
	}
	return r.version, nil
}

func (r *fakeTargetVersionReader) ObserveMigrationRestoreRoute(context.Context) error {
	r.routeCalls++
	return r.routeErr
}

func TestTargetRuntimeVersionObservation(t *testing.T) {
	tests := []struct {
		name, source, declared, observed, result, reason string
		err                                              error
	}{
		{"older target", "2026.12.2", "2026.11.0", "2026.11.0", "Fail", "TargetVersionDowngrade", nil},
		{"equal target", "2026.12.2", "2026.12.2", "2026.12.2", "Pass", "TargetVersionObserved", nil},
		{"newer target", "2026.12.2", "2027.1.0", "2027.1.0", "Pass", "TargetVersionObserved", nil},
		{"different runtime", "2026.12.2", "2027.1.0", "2026.12.2", "Fail", "TargetVersionMismatch", nil},
		{"custom declaration", "2026.12.2", "custom", "2027.1.0", "Unknown", "TargetVersionUncomparable", nil},
		{"prerelease runtime", "2026.12.2", "2027.1.0", "2027.1.0-rc.1", "Unknown", "TargetVersionUncomparable", nil},
		{"missing source", "", "2027.1.0", "2027.1.0", "Unknown", "TargetVersionUncomparable", nil},
		{"unavailable target", "2026.12.2", "2027.1.0", "", "Unknown", "TargetVersionUnavailable", errors.New("private response")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			check := observeTargetRuntimeVersion(context.Background(), &fakeTargetVersionReader{version: tt.observed, err: tt.err}, tt.source, tt.declared)
			if check.ID != "target-runtime-version" || check.Stage != "restore" || check.Result != tt.result || check.Reason != tt.reason {
				t.Fatalf("unexpected observation: %#v", check)
			}
			if check.Result != "Pass" && check.Remediation == "" {
				t.Fatal("blocked check lacks remediation")
			}
		})
	}
}

func TestTargetRestoreRouteIsRequiredAfterVersionObservation(t *testing.T) {
	for _, tt := range []struct {
		name, source, declared, observed, result string
		routeErr                                 error
		wantCalls                                int
	}{
		{"matching and advertised", "2026.11.0", "2026.11.0", "2026.11.0", "Pass", nil, 1},
		{"unavailable route", "2026.11.0", "2026.11.0", "2026.11.0", "Unknown", errors.New("private upstream"), 1},
		{"mismatched version", "2026.11.0", "2026.12.2", "2026.11.0", "Fail", nil, 0},
		{"downgrade", "2026.12.2", "2026.11.0", "2026.11.0", "Fail", nil, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			reader := &fakeTargetVersionReader{version: tt.observed, routeErr: tt.routeErr}
			check := observeTargetRestoreInterface(context.Background(), reader, tt.source, tt.declared)
			if check.Result != tt.result || check.ID != "target-capability" || check.Stage != "restore" ||
				reader.routeCalls != tt.wantCalls || check.Result != "Pass" && check.Remediation == "" {
				t.Fatalf("check=%#v routeCalls=%d", check, reader.routeCalls)
			}
		})
	}
}
