package cli

import (
	"context"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
)

const (
	homeAssistantLabelName     = "app.kubernetes.io/name"
	homeAssistantLabelInstance = "app.kubernetes.io/instance"
	homeAssistantLabelValue    = "homeassistant"
)

func homeLabels(home string) client.MatchingLabels {
	return client.MatchingLabels{
		homeAssistantLabelName:     homeAssistantLabelValue,
		homeAssistantLabelInstance: home,
	}
}

func readHome(ctx context.Context, reader client.Reader, namespace, name string) (*hav1.HomeAssistant, error) {
	home := &hav1.HomeAssistant{}
	err := reader.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, home)
	if err == nil {
		return home, nil
	}
	switch {
	case apierrors.IsNotFound(err):
		return nil, fmt.Errorf("HomeAssistant %s/%s was not found in the selected namespace and context", namespace, name)
	case apierrors.IsForbidden(err), apierrors.IsUnauthorized(err):
		return nil, fmt.Errorf("cannot read HomeAssistant %s/%s: access denied", namespace, name)
	default:
		availability, reason := ClassifyError(err)
		return nil, fmt.Errorf("cannot read HomeAssistant %s/%s (%s): %s", namespace, name, availability, reason)
	}
}

func haAvailabilityObservation(ha *hav1.HomeAssistant, freshness Freshness, collectedAt metav1.Time) Observation {
	observation := Observation{
		Category:     "application",
		Source:       "HomeAssistant.status.conditions[Ready]",
		Value:        "unknown",
		ObservedAt:   &collectedAt,
		Freshness:    freshness,
		Availability: AvailabilityAvailable,
	}
	condition := findCondition(ha.Status.Conditions, "Ready")
	if condition == nil {
		observation.Availability = AvailabilityNotObserved
		observation.Freshness = FreshnessUnknown
		observation.Reason = "Ready condition is not present"
		return observation
	}
	if freshness != FreshnessCurrent || conditionFreshness(condition, ha.Generation) != FreshnessCurrent {
		observation.Freshness = FreshnessStale
		observation.Reason = "Ready condition is stale for the current generation"
		return observation
	}
	switch condition.Status {
	case metav1.ConditionTrue:
		if ha.Status.Ready {
			observation.Value = "available"
		} else {
			observation.Value = "unknown"
			observation.Reason = "Ready=True conflicts with status.ready=false"
		}
	case metav1.ConditionFalse:
		observation.Value = "unavailable"
		observation.Reason = SanitizeMessage(fmt.Sprintf("%s: %s", condition.Reason, condition.Message))
	default:
		observation.Reason = SanitizeMessage(fmt.Sprintf("%s: %s", condition.Reason, condition.Message))
	}
	return observation
}

func backupObservation(ha *hav1.HomeAssistant, freshness Freshness) Observation {
	observation := Observation{
		Category:     "backup",
		Source:       "HomeAssistant.status.backup",
		Freshness:    freshness,
		Availability: AvailabilityNotObserved,
	}
	if ha.Status.Backup == nil {
		observation.Freshness = FreshnessUnknown
		observation.Reason = "no backup observation in HomeAssistant status"
		return observation
	}
	observation.Availability = AvailabilityAvailable
	observation.ObservedAt = ha.Status.Backup.ObservedAt
	observation.Value = "observed"
	if condition := findCondition(ha.Status.Conditions, "BackupObservationReady"); condition != nil {
		if condition.Status != metav1.ConditionTrue || condition.Reason != "Observed" {
			observation.Availability = AvailabilityNotObserved
			observation.Value = "unobserved"
			observation.Reason = SanitizeMessage(fmt.Sprintf("%s=%s (%s): %s", condition.Type, condition.Status, condition.Reason, condition.Message))
		}
	} else {
		observation.Freshness = FreshnessUnknown
		observation.Reason = "BackupObservationReady condition is not present"
	}
	return observation
}

func collectPods(ctx context.Context, reader client.Reader, namespace, home string, collectedAt metav1.Time) ([]PodView, Observation) {
	observation := Observation{
		Category:     "infrastructure",
		Source:       "pods",
		ObservedAt:   &collectedAt,
		Freshness:    FreshnessCurrent,
		Availability: AvailabilityAvailable,
	}
	list := &corev1.PodList{}
	if err := reader.List(ctx, list, client.InNamespace(namespace), homeLabels(home)); err != nil {
		return nil, errorObservation("infrastructure", "pods", err)
	}
	pods := make([]PodView, 0, len(list.Items))
	for i := range list.Items {
		pod := &list.Items[i]
		view := PodView{Name: pod.Name, Phase: string(pod.Status.Phase)}
		for _, condition := range pod.Status.Conditions {
			if condition.Type == corev1.PodReady && condition.Status == corev1.ConditionTrue {
				view.Ready = true
			}
		}
		for _, status := range pod.Status.ContainerStatuses {
			view.Restarts += status.RestartCount
		}
		pods = append(pods, view)
	}
	sortPods(pods)
	return pods, observation
}

func collectPVCs(ctx context.Context, reader client.Reader, namespace, home string, collectedAt metav1.Time) ([]PVCView, Observation) {
	observation := Observation{
		Category:     "infrastructure",
		Source:       "persistentvolumeclaims",
		ObservedAt:   &collectedAt,
		Freshness:    FreshnessCurrent,
		Availability: AvailabilityAvailable,
	}
	list := &corev1.PersistentVolumeClaimList{}
	if err := reader.List(ctx, list, client.InNamespace(namespace), homeLabels(home)); err != nil {
		return nil, errorObservation("infrastructure", "persistentvolumeclaims", err)
	}
	pvcs := make([]PVCView, 0, len(list.Items))
	for i := range list.Items {
		pvc := &list.Items[i]
		view := PVCView{Name: pvc.Name, Phase: string(pvc.Status.Phase)}
		if quantity, ok := pvc.Status.Capacity[corev1.ResourceStorage]; ok {
			view.Capacity = quantity.String()
		}
		if pvc.Spec.StorageClassName != nil {
			view.StorageClass = *pvc.Spec.StorageClassName
		}
		pvcs = append(pvcs, view)
	}
	sortPVCs(pvcs)
	return pvcs, observation
}

func CollectStatus(ctx context.Context, api *APIClient, namespace, name, contextName string) (*StatusReport, error) {
	if api == nil || api.Reader == nil {
		return nil, fmt.Errorf("Kubernetes read client is not configured")
	}
	home, err := readHome(ctx, api.Reader, namespace, name)
	if err != nil {
		return nil, err
	}
	collectedAt := metav1.NewTime(time.Now().UTC())
	freshness := FreshnessFor(home.Generation, home.Status.ObservedGeneration)
	pods, podsObservation := collectPods(ctx, api.Reader, namespace, name, collectedAt)
	pvcs, pvcsObservation := collectPVCs(ctx, api.Reader, namespace, name, collectedAt)
	haObservation := haAvailabilityObservation(home, freshness, collectedAt)
	backupObs := backupObservation(home, freshness)

	report := &StatusReport{
		Context:            contextName,
		Namespace:          namespace,
		Home:               name,
		CollectedAt:        collectedAt,
		Generation:         home.Generation,
		ObservedGeneration: home.Status.ObservedGeneration,
		StatusFreshness:    freshness,
		Phase:              string(home.Status.Phase),
		Ready:              home.Status.Ready,
		Version:            home.Status.Version,
		Conditions:         convertConditions(home.Status.Conditions),
		PodsObservation:    podsObservation,
		Pods:               pods,
		PVCsObservation:    pvcsObservation,
		PVCs:               pvcs,
		HAAvailability:     haObservation,
		Backup:             buildBackupView(home, backupObs),
	}
	report.Sync = collectSync(ctx, api.Reader, namespace, name, collectedAt)

	if podsObservation.Availability != AvailabilityAvailable {
		report.PartialErrors = append(report.PartialErrors, podsObservation)
	}
	if pvcsObservation.Availability != AvailabilityAvailable {
		report.PartialErrors = append(report.PartialErrors, pvcsObservation)
	}
	for _, kind := range report.Sync {
		if kind.Observation.Availability != AvailabilityAvailable {
			report.PartialErrors = append(report.PartialErrors, kind.Observation)
		}
	}

	report.Readiness = ReadinessView{
		Infrastructure: AssessInfrastructure(podsObservation, pvcsObservation, pods, pvcs),
		Application:    AssessApplication(home, freshness),
		Backup:         AssessBackup(home, freshness, backupObs),
	}
	return report, nil
}
