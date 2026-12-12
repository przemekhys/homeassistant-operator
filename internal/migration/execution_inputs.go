package migration

import (
	"context"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
)

// ExecutionInputs is a direct-reader snapshot used immediately before request
// acceptance. It never relies on a controller cache or status observation.
type ExecutionInputs struct {
	Operation       *hav1alpha1.HomeAssistantMigration
	SourceToken     *hav1alpha1.MigrationSecretIdentity
	RecoveryKey     *hav1alpha1.MigrationSecretIdentity
	ResourceVersion string
}

func ReadExecutionInputs(
	ctx context.Context,
	reader client.Reader,
	key types.NamespacedName,
	expectedUID types.UID,
	expectedResourceVersion string,
) (*ExecutionInputs, error) {
	if reader == nil || key.Namespace == "" || key.Name == "" || expectedUID == "" || expectedResourceVersion == "" {
		return nil, fmt.Errorf("authoritative execution inputs are incomplete")
	}
	op := &hav1alpha1.HomeAssistantMigration{}
	if err := reader.Get(ctx, key, op); err != nil {
		return nil, fmt.Errorf("read migration operation: %w", err)
	}
	if op.UID != expectedUID || op.ResourceVersion != expectedResourceVersion {
		return nil, fmt.Errorf("migration operation identity changed")
	}
	source, err := ReadSecretIdentity(ctx, reader, op.Namespace, op.Spec.SourceTokenSecretRef)
	if err != nil {
		return nil, err
	}
	recovery, err := ReadSecretIdentity(ctx, reader, op.Namespace, op.Spec.RecoveryKeySecretRef)
	if err != nil {
		return nil, err
	}
	return &ExecutionInputs{
		Operation: op, SourceToken: source, RecoveryKey: recovery, ResourceVersion: op.ResourceVersion,
	}, nil
}

func ReadSecretIdentity(ctx context.Context, reader client.Reader, namespace string, ref *corev1.SecretKeySelector) (*hav1alpha1.MigrationSecretIdentity, error) {
	if reader == nil || strings.TrimSpace(namespace) == "" || ref == nil ||
		strings.TrimSpace(ref.Name) == "" || strings.TrimSpace(ref.Key) == "" ||
		(ref.Optional != nil && *ref.Optional) {
		return nil, fmt.Errorf("required credential reference is missing")
	}
	secret := &corev1.Secret{}
	if err := reader.Get(ctx, client.ObjectKey{Namespace: namespace, Name: ref.Name}, secret); err != nil ||
		secret.UID == "" || secret.ResourceVersion == "" || len(secret.Data[ref.Key]) == 0 {
		return nil, fmt.Errorf("required credential is unavailable")
	}
	return &hav1alpha1.MigrationSecretIdentity{
		Name: ref.Name, Key: ref.Key, UID: string(secret.UID), ResourceVersion: secret.ResourceVersion,
	}, nil
}
