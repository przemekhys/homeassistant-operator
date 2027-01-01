package cli

import (
	"context"
	"fmt"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
)

func restoreEnabled(home *hav1.HomeAssistant) bool {
	return home.Spec.Alpha != nil && home.Spec.Alpha.MigrationRestore != nil && home.Spec.Alpha.MigrationRestore.Enabled
}

func collectRelatedRestoreMigrations(items []hav1alpha1.HomeAssistantMigration, home *hav1.HomeAssistant) (related []hav1alpha1.HomeAssistantMigration, checks []CheckResult, ambiguous bool) {
	homeUID := string(home.UID)
	for i := range items {
		migration := &items[i]
		if migration.Spec.Target.Name != home.Name {
			continue
		}
		targetUID := migration.Spec.Target.UID
		switch {
		case homeUID != "" && targetUID == homeUID:
			related = append(related, *migration)
		case homeUID != "" && targetUID != "" && targetUID != homeUID:
			// A migration for another object with a similar name is not this home.
			continue
		default:
			ambiguous = true
			checks = append(checks, checkUnknown(
				fmt.Sprintf("cannot confirm whether migration %s targets this HomeAssistant: target UID %q does not uniquely match HomeAssistant UID %q", migration.Name, targetUID, homeUID),
				fmt.Sprintf("Inspect HomeAssistantMigration %s and verify spec.target.name/uid before treating it as a restore blocker", migration.Name),
				fmt.Sprintf("migration spec.target.name=%q", migration.Spec.Target.Name),
			))
		}
	}
	return related, checks, ambiguous
}

func checkRestore(ctx context.Context, api *APIClient, namespace string, home *hav1.HomeAssistant) CategoryResult {
	list := &hav1alpha1.HomeAssistantMigrationList{}
	if err := api.Reader.List(ctx, list, client.InNamespace(namespace)); err != nil {
		availability, reason := ClassifyError(err)
		return newCategory(CategoryRestore, []CheckResult{
			checkUnknown(
				fmt.Sprintf("cannot inspect HomeAssistantMigration resources: %s", reason),
				"Verify read access to homeassistantmigrations and re-run doctor; do not assume restore is unblocked",
				fmt.Sprintf("availability=%s", availability),
			),
		})
	}
	related, checks, ambiguous := collectRelatedRestoreMigrations(list.Items, home)
	if len(related) == 0 && !ambiguous {
		if restoreEnabled(home) {
			return newCategory(CategoryRestore, []CheckResult{
				checkProblem(
					"restore preparation is enabled but no HomeAssistantMigration targets this HomeAssistant",
					"Inspect the migration operation or disable spec.alpha.migrationRestore until a matching migration is approved; the workload may remain held",
					"spec.alpha.migrationRestore.enabled=true with no related HomeAssistantMigration",
				),
			})
		}
		return newCategory(CategoryRestore, []CheckResult{
			checkOK("no restore blockers were observed: no HomeAssistantMigration targets this HomeAssistant"),
		})
	}
	for i := range related {
		checks = append(checks, evaluateMigrationRestore(&related[i])...)
	}
	if len(checks) == 0 {
		checks = append(checks, checkUnknown("restore blocker checks produced no result", "Inspect related HomeAssistantMigration resources"))
	}
	return newCategory(CategoryRestore, checks)
}

func migrationReadyChecks(migration *hav1alpha1.HomeAssistantMigration) (string, []CheckResult, bool) {
	ready := findCondition(migration.Status.Conditions, "Ready")
	if ready == nil {
		return "", []CheckResult{checkUnknown(
			fmt.Sprintf("migration %s has no Ready condition", migration.Name),
			fmt.Sprintf("Inspect HomeAssistantMigration %s status and events; readiness is unconfirmed", migration.Name),
		)}, true
	}
	if migration.Generation > 0 && ready.ObservedGeneration > 0 && ready.ObservedGeneration != migration.Generation {
		return "", []CheckResult{checkUnknown(
			fmt.Sprintf("migration %s Ready condition is stale (generation %d, condition observed %d)", migration.Name, migration.Generation, ready.ObservedGeneration),
			fmt.Sprintf("Wait for the operator to observe HomeAssistantMigration %s, then re-run doctor", migration.Name),
		)}, true
	}
	switch ready.Status {
	case metav1.ConditionFalse:
		return CheckProblem, []CheckResult{checkProblem(
			fmt.Sprintf("migration %s reports a restore blocker: %s: %s", migration.Name, ready.Reason, SanitizeMessage(ready.Message)),
			fmt.Sprintf("Review HomeAssistantMigration %s conditions and preflight; resolve the reported cause before retrying restore. This CLI will not retry or modify the restore", migration.Name),
			fmt.Sprintf("Ready=False reason=%s", ready.Reason),
		)}, true
	case metav1.ConditionUnknown:
		return CheckUnknown, []CheckResult{checkUnknown(
			fmt.Sprintf("migration %s readiness is unknown: %s: %s", migration.Name, ready.Reason, SanitizeMessage(ready.Message)),
			fmt.Sprintf("Inspect HomeAssistantMigration %s and verify its preflight evidence, then re-run doctor", migration.Name),
		)}, true
	case metav1.ConditionTrue:
		return CheckOK, nil, false
	default:
		return "", nil, false
	}
}

func migrationPreflightChecks(migration *hav1alpha1.HomeAssistantMigration, readyResult string) ([]CheckResult, bool) {
	if migration.Status.Execution == nil || migration.Status.Execution.Preflight == nil {
		return []CheckResult{checkUnknown(
			fmt.Sprintf("migration %s has no preflight observation", migration.Name),
			fmt.Sprintf("Inspect HomeAssistantMigration %s status and wait for preflight evidence before treating restore as unblocked", migration.Name),
		)}, true
	}
	execution := migration.Status.Execution
	preflight := execution.Preflight
	if execution.ObservedGeneration > 0 && migration.Generation > 0 && execution.ObservedGeneration != migration.Generation {
		return []CheckResult{checkUnknown(
			fmt.Sprintf("migration %s preflight observation is stale (generation %d, observed %d)", migration.Name, migration.Generation, execution.ObservedGeneration),
			fmt.Sprintf("Wait for HomeAssistantMigration %s preflight to refresh, then re-run doctor", migration.Name),
		)}, true
	}
	if len(preflight.Checks) == 0 {
		if preflight.Ready {
			return []CheckResult{checkUnknown(
				fmt.Sprintf("migration %s preflight reports ready without observed checks", migration.Name),
				fmt.Sprintf("Inspect HomeAssistantMigration %s and verify its preflight evidence; ready without evidence is not treated as pass", migration.Name),
			)}, true
		}
		return []CheckResult{checkProblem(
			fmt.Sprintf("migration %s preflight is not ready and has no check details", migration.Name),
			fmt.Sprintf("Inspect HomeAssistantMigration %s conditions and re-run the migration preflight; do not bypass restore gates", migration.Name),
		)}, true
	}
	var checks []CheckResult
	var passed []string
	for _, check := range preflight.Checks {
		reason := SanitizeMessage(check.Reason)
		nextStep := SanitizeMessage(check.Remediation)
		if nextStep == "" {
			nextStep = fmt.Sprintf("Resolve migration %s preflight check %q and re-check the migration; unknown is never treated as pass", migration.Name, check.ID)
		}
		switch check.Result {
		case "Pass":
			passed = append(passed, check.ID)
		case "Fail":
			checks = append(checks, checkProblem(
				fmt.Sprintf("migration %s preflight check %q failed: %s", migration.Name, check.ID, reason),
				nextStep,
				fmt.Sprintf("stage=%s result=Fail", valueOrUnknown(check.Stage)),
			))
		case "Unknown":
			checks = append(checks, checkUnknown(
				fmt.Sprintf("migration %s preflight check %q is unknown: %s", migration.Name, check.ID, reason),
				nextStep,
				fmt.Sprintf("stage=%s result=Unknown", valueOrUnknown(check.Stage)),
			))
		default:
			checks = append(checks, checkUnknown(
				fmt.Sprintf("migration %s preflight check %q has an unrecognized result %q", migration.Name, check.ID, check.Result),
				fmt.Sprintf("Inspect HomeAssistantMigration %s and re-run migration diagnostics; unrecognized results are not treated as pass", migration.Name),
			))
		}
	}
	if len(passed) == len(preflight.Checks) && readyResult == CheckOK {
		checks = append(checks, checkOK(
			fmt.Sprintf("migration %s has no observed restore blockers", migration.Name),
			fmt.Sprintf("Ready=True; %d preflight check(s) passed: %s", len(passed), joinStrings(passed)),
		))
	}
	return checks, len(checks) > 0
}

func evaluateMigrationRestore(migration *hav1alpha1.HomeAssistantMigration) []CheckResult {
	readyResult, checks, migrationChecks := migrationReadyChecks(migration)
	preflightChecks, preflightFinding := migrationPreflightChecks(migration, readyResult)
	checks = append(checks, preflightChecks...)
	migrationChecks = migrationChecks || preflightFinding
	if !migrationChecks {
		if readyResult == CheckOK {
			checks = append(checks, checkOK(
				fmt.Sprintf("migration %s reports Ready=True with no observed blockers", migration.Name),
				"Ready condition is current for the migration generation",
			))
		} else {
			checks = append(checks, checkUnknown(
				fmt.Sprintf("migration %s has no observed readiness result", migration.Name),
				fmt.Sprintf("Inspect HomeAssistantMigration %s conditions", migration.Name),
			))
		}
	}
	return checks
}
