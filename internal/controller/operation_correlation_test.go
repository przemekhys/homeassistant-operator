package controller

import (
	"testing"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
)

func TestDurableOperationIdentifiersAreIndependentOfTraces(t *testing.T) {
	migration := &hav1alpha1.HomeAssistantMigration{
		Spec: hav1alpha1.HomeAssistantMigrationSpec{
			ExecutionRequests: []hav1alpha1.MigrationExecutionRequest{
				{OperationUID: "operation-1", RequestID: "request-a"},
			},
		},
	}
	if got := migrationOperationIdentifier(migration); got != "operation-1" {
		t.Fatalf("migration id = %q", got)
	}
	// Repeating the same durable request across reconciles/restart keeps the ID.
	if got := migrationOperationIdentifier(migration); got != "operation-1" {
		t.Fatalf("repeated migration id = %q", got)
	}
	migration.Spec.ExecutionRequests = append(migration.Spec.ExecutionRequests, hav1alpha1.MigrationExecutionRequest{OperationUID: "operation-2"})
	if got := migrationOperationIdentifier(migration); got != "operation-2" {
		t.Fatalf("new request must have its own durable id, got %q", got)
	}

	ha := &hav1.HomeAssistant{Status: hav1.HomeAssistantStatus{Backup: &hav1.BackupStatus{
		Request: &hav1.BackupRequestStatus{ID: "backup-request-1"},
	}}}
	if got := backupOperationIdentifier(ha); got != "backup-request-1" {
		t.Fatalf("backup id = %q", got)
	}
	config := &hav1.HomeAssistantConfiguration{Status: hav1.HomeAssistantConfigurationStatus{ConfigHash: "abc123"}}
	if got := configOperationIdentifier(config); got != "config-abc123" {
		t.Fatalf("config id = %q", got)
	}
	repo := &hav1.HomeAssistantCommunityRepository{}
	repo.Generation = 4
	if got := repositoryOperationIdentifier(repo); got != "generation-4" {
		t.Fatalf("repo id = %q", got)
	}
	if migrationOperationIdentifier(nil) != "" || backupOperationIdentifier(nil) != "" || configOperationIdentifier(nil) != "" || repositoryOperationIdentifier(nil) != "" {
		t.Fatal("nil object must yield no operation id")
	}
}
