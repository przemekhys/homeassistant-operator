package migration

import (
	"context"
	"fmt"

	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Cancel requests that no new migration stages be started. It only writes the
// cancelRequested bit and uses the fetched resourceVersion for concurrency.
func Cancel(ctx context.Context, kube client.Client, namespace, name string) error {
	op := &hav1alpha1.HomeAssistantMigration{}
	if err := kube.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, op); err != nil {
		return fmt.Errorf("read migration for cancellation: %w", err)
	}
	if op.Spec.CancelRequested {
		return nil
	}
	op.Spec.CancelRequested = true
	if err := kube.Update(ctx, op); err != nil {
		return fmt.Errorf("request migration cancellation: %w", err)
	}
	return nil
}
