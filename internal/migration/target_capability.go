package migration

import (
	"context"
	"strings"

	ha "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
)

type targetVersionReader interface {
	MigrationOnboardingCoreVersion(context.Context) (string, error)
}

type targetOnboardingReader interface {
	targetVersionReader
	ObserveMigrationRestoreRoute(context.Context) error
}

// observeTargetRuntimeVersion only compares versions. Callers must separately
// establish target identity, trusted transport and restore capability.
func observeTargetRuntimeVersion(ctx context.Context, reader targetVersionReader, source, declared string) ha.MigrationPreflightCheck {
	check := ha.MigrationPreflightCheck{
		ID: "target-runtime-version", Stage: "restore", Result: "Unknown", Reason: "TargetVersionUnavailable",
		Remediation: "verify access to the running target and rerun the restore checks",
	}
	if ctx == nil || reader == nil {
		return check
	}
	version, err := reader.MigrationOnboardingCoreVersion(ctx)
	if err != nil || strings.TrimSpace(version) == "" {
		return check
	}
	if CheckVersionDirection(source, source) != nil || CheckVersionDirection(declared, declared) != nil ||
		CheckVersionDirection(version, version) != nil {
		check.Reason = "TargetVersionUncomparable"
		check.Remediation = "use comparable stable source and target versions and rerun the checks"
		return check
	}
	if declared != version {
		check.Result, check.Reason = "Fail", "TargetVersionMismatch"
		check.Remediation = "resolve the difference between the declared and running target versions"
		return check
	}
	if CheckVersionDirection(source, version) != nil {
		check.Result, check.Reason = "Fail", "TargetVersionDowngrade"
		check.Remediation = "use a target version not older than the source"
		return check
	}
	check.Result, check.Reason, check.Remediation = "Pass", "TargetVersionObserved", ""
	return check
}

// observeTargetRestoreInterface verifies only a comparable live version and
// a read-only route advertisement. It never asserts restore has succeeded.
func observeTargetRestoreInterface(ctx context.Context, reader targetOnboardingReader, source, declared string) ha.MigrationPreflightCheck {
	check := observeTargetRuntimeVersion(ctx, reader, source, declared)
	check.ID = "target-capability"
	if check.Result != "Pass" {
		return check
	}
	if err := reader.ObserveMigrationRestoreRoute(ctx); err != nil {
		check.Result, check.Reason = "Unknown", "TargetRestoreRouteUnconfirmed"
		check.Remediation = "verify the target onboarding interface and rerun preflight"
		return check
	}
	check.Reason = "TargetRestoreRouteAdvertised"
	return check
}
