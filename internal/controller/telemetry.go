package controller

import (
	"context"
	"fmt"
	"strings"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/telemetry"
	"go.opentelemetry.io/otel/attribute"
	ctrl "sigs.k8s.io/controller-runtime"
)

// reconcileWaiting reports the normal requeue path without treating it as an
// error. Requeue is deprecated by controller-runtime but remains part of the
// existing metric contract.
func reconcileWaiting(result ctrl.Result) bool {
	//nolint:staticcheck // preserve the existing Requeue compatibility contract
	return result.Requeue || result.RequeueAfter > 0
}

// traceResultStep wraps a meaningful reconcile stage in a child span. It is
// intentionally limited to coarse operational stages that answer "what are we
// waiting for?", not every helper function.
func traceResultStep(
	ctx context.Context,
	name, stage string,
	fn func(context.Context) (ctrl.Result, error),
) (ctrl.Result, error) {
	telemetry.SetStage(ctx, stage)
	ctx, span := telemetry.StartOperation(ctx, name, attribute.String("stage", stage))
	result, err := fn(ctx)
	telemetry.EndOperation(span, reconcileWaiting(result), err)
	return result, err
}

func traceErrorStep(
	ctx context.Context,
	name, stage string,
	fn func(context.Context) error,
) error {
	telemetry.SetStage(ctx, stage)
	ctx, span := telemetry.StartOperation(ctx, name, attribute.String("stage", stage))
	err := fn(ctx)
	telemetry.EndOperation(span, false, err)
	return err
}

// migrationOperationIdentifier reuses the durable, existing operation identity.
// It is never derived from a trace ID and never used as a metric label.
func migrationOperationIdentifier(migration *hav1alpha1.HomeAssistantMigration) string {
	if migration == nil {
		return ""
	}
	for i := len(migration.Spec.ExecutionRequests) - 1; i >= 0; i-- {
		if id := strings.TrimSpace(migration.Spec.ExecutionRequests[i].OperationUID); id != "" {
			return id
		}
	}
	for i := len(migration.Spec.Approvals) - 1; i >= 0; i-- {
		if id := strings.TrimSpace(migration.Spec.Approvals[i].OperationUID); id != "" {
			return id
		}
	}
	return ""
}

func backupOperationIdentifier(ha *hav1.HomeAssistant) string {
	if ha == nil || ha.Status.Backup == nil {
		return ""
	}
	if request := ha.Status.Backup.Request; request != nil && strings.TrimSpace(request.ID) != "" {
		return request.ID
	}
	if attempt := ha.Status.Backup.LastAttempt; attempt != nil && strings.TrimSpace(attempt.RequestID) != "" {
		return attempt.RequestID
	}
	return ""
}

func configOperationIdentifier(config *hav1.HomeAssistantConfiguration) string {
	if config == nil || strings.TrimSpace(config.Status.ConfigHash) == "" {
		return ""
	}
	return "config-" + config.Status.ConfigHash
}

func repositoryOperationIdentifier(repo *hav1.HomeAssistantCommunityRepository) string {
	if repo == nil || repo.Generation <= 0 {
		return ""
	}
	return fmt.Sprintf("generation-%d", repo.Generation)
}
