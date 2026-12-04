package migration

import (
	"context"
	"fmt"

	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Abort appends one durable, evidence-free abort decision for an accepted
// request. It never retries or deletes work.
func Abort(ctx context.Context, kube client.Client, namespace, name, stage, requestID string) error {
	op := &hav1alpha1.HomeAssistantMigration{}
	if err := kube.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, op); err != nil {
		return fmt.Errorf("read migration for abort: %w", err)
	}
	for _, resolution := range op.Spec.Resolutions {
		if resolution.Stage == stage && resolution.RequestID == requestID && resolution.Decision == "Abort" {
			return nil
		}
	}
	op.Spec.Resolutions = append(op.Spec.Resolutions, hav1alpha1.MigrationResolution{
		Version: "v1", Stage: stage, RequestID: requestID, Decision: "Abort",
	})
	if err := kube.Update(ctx, op); err != nil {
		return fmt.Errorf("record migration abort: %w", err)
	}
	return nil
}
