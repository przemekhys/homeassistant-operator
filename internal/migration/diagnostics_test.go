package migration

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

const diagnosticsTestKey = "diagnostics-test-pseudonym-key"

func diagnosticsFixture() *hav1alpha1.HomeAssistantMigration {
	requestID := "sha256:" + strings.Repeat("a", 64)
	return &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{
			Name: "migration", Namespace: "home", UID: types.UID("operation-uid-canary"),
		},
		Spec: hav1alpha1.HomeAssistantMigrationSpec{
			ExecutionProtocol: "v1",
			SourceID:          "http://user:pass@ha-source.local:8123/path?token=source-token-canary",
			SourceEndpoint:    "http://user:pass@ha-source.local:8123/path?token=source-token-canary",
			Target:            hav1alpha1.MigrationTarget{Name: "target-name-canary", UID: "target-uid-canary"},
			ReportID:          "report-id-canary",
			SourceTokenSecretRef: &corev1.SecretKeySelector{
				LocalObjectReference: corev1.LocalObjectReference{Name: "source-secret-canary"},
				Key:                  "token-key-canary",
			},
			RecoveryKeySecretRef: &corev1.SecretKeySelector{
				LocalObjectReference: corev1.LocalObjectReference{Name: "recovery-secret-canary"},
				Key:                  "recovery-key-canary",
			},
			Archive: &hav1alpha1.MigrationArchive{
				BackupID: "backup-id-canary", AgentID: "agent-id-canary", Digest: "backup-digest-canary",
			},
			Verification: []hav1alpha1.MigrationVerificationItem{{
				Kind: "TodoItems", ID: "todo-canary", ExpectedDigest: "expected-digest-canary",
			}},
			ExecutionRequests: []hav1alpha1.MigrationExecutionRequest{{
				Version: "v1", Stage: "backup", RequestID: requestID,
			}},
			ExecutionAttempts:   []hav1alpha1.MigrationExecutionAttempt{{Stage: "backup", RequestID: requestID}},
			ExecutionDispatches: []hav1alpha1.MigrationExecutionAttempt{{Stage: "backup", RequestID: requestID}},
			Resolutions: []hav1alpha1.MigrationResolution{{
				Version: "v1", RequestID: requestID, Stage: "backup", Decision: "Abort",
			}},
		},
		Status: hav1alpha1.HomeAssistantMigrationStatus{
			Phase: "BackupInProgress",
			Conditions: []metav1.Condition{{
				Type: "Progressing", Reason: "BackupRunning", Message: "token=condition-message-canary",
			}},
			Execution: &hav1alpha1.MigrationExecutionStatus{
				Preflight: &hav1alpha1.MigrationPreflightStatus{Checks: []hav1alpha1.MigrationPreflightCheck{{
					ID: "network", Result: "Fail",
					Reason: "https://user:pass@host/path?token=preflight-reason-canary",
				}}},
				Verification: &hav1alpha1.MigrationVerificationStatus{
					ResultDigest: "result-digest-canary", AccessVerified: true,
				},
			},
		},
	}
}

func TestDiagnosticsAreAllowlistedAndNeverContainRawInputs(t *testing.T) {
	op := diagnosticsFixture()
	view, err := diagnosticsForMigration(op, []byte(diagnosticsTestKey), time.Unix(1700000000, 0).UTC())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	for _, canary := range []string{
		"operation-uid-canary", "target-name-canary", "target-uid-canary", "report-id-canary",
		"source-token-canary", "source-secret-canary", "token-key-canary", "recovery-secret-canary",
		"recovery-key-canary", "backup-id-canary", "agent-id-canary", "backup-digest-canary",
		"todo-canary", "expected-digest-canary", "condition-message-canary", "preflight-reason-canary",
		"result-digest-canary", "user:pass", "ha-source.local",
	} {
		if strings.Contains(string(raw), canary) {
			t.Fatalf("diagnostics leaked %q: %s", canary, raw)
		}
	}
	for _, required := range []string{
		`"schemaVersion":"migration-diagnostics/v1"`,
		`"phase":"BackupInProgress"`,
		`"reason":"BackupRunning"`,
		`"operation":"id-`,
		`"target":"id-`,
		`"stage":"backup"`,
		`"resolution":"Abort"`,
		`"id":"network"`,
		`"id":"restore-verification"`,
	} {
		if !strings.Contains(string(raw), required) {
			t.Fatalf("diagnostics lacks %q: %s", required, raw)
		}
	}
	if err := ValidateDiagnosticsJSON(raw); err != nil {
		t.Fatalf("diagnostics allowlist rejected its own report: %v", err)
	}
}

func TestDiagnosticsNeverLiftUnknownOrPartialStateToSuccess(t *testing.T) {
	op := diagnosticsFixture()
	op.Status = hav1alpha1.HomeAssistantMigrationStatus{}
	view, err := diagnosticsForMigration(op, []byte(diagnosticsTestKey), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if view.Phase != "Unknown" || len(view.Checks) != 0 || len(view.Stages) != 1 {
		t.Fatalf("unexpected partial diagnostics: %#v", view)
	}
	if view.Stages[0].Resolution != "Abort" || !view.Stages[0].Attempted || !view.Stages[0].Dispatched {
		t.Fatalf("durable request history lost from diagnostics: %#v", view.Stages[0])
	}

	op.Status.Phase = "Completed"
	op.Status.Execution = &hav1alpha1.MigrationExecutionStatus{
		Verification: &hav1alpha1.MigrationVerificationStatus{AccessVerified: true, ResultDigest: "sha256:" + strings.Repeat("b", 64)},
	}
	view, err = diagnosticsForMigration(op, []byte(diagnosticsTestKey), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if view.Phase != "Completed" || len(view.Checks) != 1 || view.Checks[0].Result != "Pass" {
		t.Fatalf("unexpected success diagnostics: %#v", view)
	}
}

func TestDiagnosticsPseudonymsAreLocalStableAndNotSerialized(t *testing.T) {
	op := diagnosticsFixture()
	first, err := diagnosticsForMigration(op, []byte(diagnosticsTestKey), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	second, err := diagnosticsForMigration(op, []byte(diagnosticsTestKey), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	other, err := diagnosticsForMigration(op, []byte("different-local-key"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if first.Operation != second.Operation || first.Operation == other.Operation {
		t.Fatal("pseudonyms are not stable for one key or leaked across keys")
	}
	raw, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), diagnosticsTestKey) || strings.Contains(string(raw), "mapping") {
		t.Fatalf("report serialized its pseudonym mapping: %s", raw)
	}
}

func TestDiagnosticsRejectUnknownFieldsAndRawIdentifiers(t *testing.T) {
	raw := []byte(`{"schemaVersion":"migration-diagnostics/v1","observedAt":"2026-01-01T00:00:00Z",` +
		`"phase":"Completed","sourceID":"http://raw-source"}`)
	if err := ValidateDiagnosticsJSON(raw); err == nil {
		t.Fatal("diagnostics accepted an unknown/raw field")
	}
	trailing := []byte(`{"schemaVersion":"migration-diagnostics/v1","observedAt":"2026-01-01T00:00:00Z","phase":"Completed"}{"phase":"Unknown"}`)
	if err := ValidateDiagnosticsJSON(trailing); err == nil {
		t.Fatal("diagnostics accepted a trailing document")
	}
	view := map[string]any{
		"schemaVersion": "migration-diagnostics/v1",
		"observedAt":    "2026-01-01T00:00:00Z",
		"phase":         "Completed",
		"operationUID":  "raw-operation-uid",
	}
	encoded, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateDiagnosticsJSON(encoded); err == nil {
		t.Fatal("diagnostics accepted a raw operation identifier")
	}
}

func TestStatusAndPreflightOutputsRedactSecretLikeObservations(t *testing.T) {
	op := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: "home"},
		Status: hav1alpha1.HomeAssistantMigrationStatus{
			Phase: "Blocked",
			Conditions: []metav1.Condition{{
				Type: "Progressing", Reason: "https://user:pass@source/?token=condition-canary",
			}},
			Execution: &hav1alpha1.MigrationExecutionStatus{
				Preflight: &hav1alpha1.MigrationPreflightStatus{Checks: []hav1alpha1.MigrationPreflightCheck{{
					ID: "credentials", Result: "Fail",
					Reason: "token=preflight-canary", Remediation: "https://user:pass@host/?token=remediation-canary",
				}}},
				NextActions: []hav1alpha1.MigrationNextAction{{ID: "repair", Reason: "secret=next-canary"}},
			},
		},
	}
	status, err := StatusForMigration(op)
	if err != nil {
		t.Fatal(err)
	}
	preflight, err := PreflightForMigration(op)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal([]any{status, preflight})
	if err != nil {
		t.Fatal(err)
	}
	for _, canary := range []string{"condition-canary", "preflight-canary", "remediation-canary", "next-canary", "user:pass"} {
		if strings.Contains(string(encoded), canary) {
			t.Fatalf("status projection leaked %q: %s", canary, encoded)
		}
	}
}
