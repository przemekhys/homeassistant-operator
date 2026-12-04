package controller

import (
	"context"
	"fmt"
	"reflect"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	ha "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/migration"
	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
)

// verificationTarget returns only the uniquely bound active operation and
// accepted restore request. A missing request means no sidecar yet.
func (r *HomeAssistantReconciler) verificationTarget(ctx context.Context, target *hav1.HomeAssistant) (*ha.HomeAssistantMigration, *ha.MigrationExecutionRequest, error) {
	reader := r.APIReader
	if reader == nil {
		reader = r.Client
	}
	var list ha.HomeAssistantMigrationList
	if err := reader.List(ctx, &list, client.InNamespace(target.Namespace)); err != nil {
		return nil, nil, fmt.Errorf("verification operation unavailable")
	}
	var op *ha.HomeAssistantMigration
	for i := range list.Items {
		candidate := &list.Items[i]
		if candidate.Spec.Target.Name != target.Name || candidate.Spec.Target.UID != string(target.UID) ||
			candidate.Spec.CancelRequested || !candidate.DeletionTimestamp.IsZero() || migrationprotocol.AbortRequested(candidate) {
			continue
		}
		if op != nil {
			return nil, nil, fmt.Errorf("verification operation ambiguous")
		}
		op = candidate
	}
	if op == nil {
		return nil, nil, nil
	}
	if err := migrationprotocol.ValidateAccepted(op); err != nil {
		return nil, nil, fmt.Errorf("verification operation invalid")
	}
	for i := range op.Spec.ExecutionRequests {
		if op.Spec.ExecutionRequests[i].Stage == "restore" {
			return op, &op.Spec.ExecutionRequests[i], nil
		}
	}
	return op, nil, nil
}

func (r *HomeAssistantReconciler) ensureVerificationProjection(ctx context.Context, op *ha.HomeAssistantMigration) (string, error) {
	reader := r.APIReader
	if reader == nil {
		reader = r.Client
	}
	value, err := migration.ReadPinnedCredential(ctx, reader, op.Namespace, op.Spec.TargetVerificationCredential)
	if err != nil {
		return "", fmt.Errorf("target verification credential unavailable")
	}
	name := "migration-verification-" + string(op.UID)
	key := client.ObjectKey{Namespace: op.Namespace, Name: name}
	current := &corev1.Secret{}
	if err := reader.Get(ctx, key, current); err == nil {
		owner := metav1.GetControllerOf(current)
		if owner == nil || owner.UID != op.UID || current.Immutable == nil || !*current.Immutable ||
			!reflect.DeepEqual(current.Data, map[string][]byte{"token": value}) {
			return "", fmt.Errorf("target verification projection conflicts")
		}
		return name, nil
	} else if !apierrors.IsNotFound(err) {
		return "", fmt.Errorf("target verification projection unavailable")
	}
	immutable := true
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: op.Namespace}, Immutable: &immutable, Data: map[string][]byte{"token": value}}
	if err := controllerutil.SetControllerReference(op, secret, r.Scheme); err != nil {
		return "", fmt.Errorf("target verification projection owner unavailable")
	}
	if err := r.Create(ctx, secret); err != nil {
		return "", fmt.Errorf("target verification projection creation unconfirmed")
	}
	return name, nil
}
