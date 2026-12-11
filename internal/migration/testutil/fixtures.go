// Package testutil provides non-secret migration fixtures shared by unit and
// envtest packages. It never treats policy existence as proof of isolation.
package testutil

import (
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
)

const (
	Namespace    = "home"
	OperationUID = "migration-uid"
	SourceUID    = "source-uid"
	TargetUID    = "target-uid"
)

var Digest = "sha256:" + strings.Repeat("a", 64)

func ValidOperation() *hav1alpha1.HomeAssistantMigration {
	return &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: Namespace, UID: types.UID(OperationUID)},
		Spec: hav1alpha1.HomeAssistantMigrationSpec{
			ExecutionProtocol: "v1",
			SourceID:          "https://ha.example.test",
			SourceEndpoint:    "https://ha.example.test",
			Target:            hav1alpha1.MigrationTarget{Name: "target", UID: TargetUID},
			ReportID:          "report",
			BackupScopeDigest: Digest,
			SourceTokenSecretRef: &corev1.SecretKeySelector{
				LocalObjectReference: corev1.LocalObjectReference{Name: "source-token"}, Key: "token",
			},
			RecoveryKeySecretRef: &corev1.SecretKeySelector{
				LocalObjectReference: corev1.LocalObjectReference{Name: "recovery-key"}, Key: "key",
			},
			SourceWorkload: &hav1alpha1.MigrationSourceWorkload{Kind: "Deployment", Name: "source", UID: SourceUID},
			ArchiveStorage: &hav1alpha1.MigrationArchiveStorage{PVCName: "migration-archive", DescriptorName: "migration-archive-descriptor"},
			Verification:   ValidVerification(),
		},
	}
}

func ValidVerification() []hav1alpha1.MigrationVerificationItem {
	return []hav1alpha1.MigrationVerificationItem{{
		Kind: "TodoItems", ID: "todo.example", ExpectedDigest: Digest,
	}}
}

func SourceDeployment() *appsv1.Deployment {
	replicas := int32(1)
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "source", Namespace: Namespace, UID: types.UID(SourceUID)},
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicas,
			Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "source"}},
			Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": "source"}}},
		},
	}
}

func AcceptedBackupRequest(operation *hav1alpha1.HomeAssistantMigration) hav1alpha1.MigrationExecutionRequest {
	request := hav1alpha1.MigrationExecutionRequest{
		Version: "v1", Stage: "backup", OperationUID: string(operation.UID),
		SourceID: operation.Spec.SourceID, Target: operation.Spec.Target, ReportID: operation.Spec.ReportID,
		ScopeDigest: operation.Spec.BackupScopeDigest, SourceEndpoint: operation.Spec.SourceID,
		SourceToken: &hav1alpha1.MigrationSecretIdentity{
			Name: operation.Spec.SourceTokenSecretRef.Name, Key: operation.Spec.SourceTokenSecretRef.Key, UID: "source-token-uid", ResourceVersion: "1",
		},
		RecoveryKey: &hav1alpha1.MigrationSecretIdentity{
			Name: operation.Spec.RecoveryKeySecretRef.Name, Key: operation.Spec.RecoveryKeySecretRef.Key, UID: "recovery-key-uid", ResourceVersion: "1",
		},
		ArchiveStorage: &hav1alpha1.MigrationArchiveStorage{
			PVCName: operation.Spec.ArchiveStorage.PVCName, DescriptorName: operation.Spec.ArchiveStorage.DescriptorName,
		},
	}
	verification, err := migrationprotocol.VerificationDigest(operation.Spec.Verification)
	if err != nil {
		panic(err)
	}
	request.VerificationDigest = verification
	requestID, err := migrationprotocol.RequestID(request)
	if err != nil {
		panic(err)
	}
	request.RequestID = requestID
	return request
}

func EvidenceConfigMap() *corev1.ConfigMap {
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name: "migration-backup-evidence", Namespace: Namespace,
			Labels: map[string]string{"ha.homeassistant.io/migration-uid": OperationUID},
		},
		Data: map[string]string{"requestID": Digest, "stage": "backup"},
	}
}
