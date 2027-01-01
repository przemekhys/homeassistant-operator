package cli

import (
	"context"
	"sort"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
)

const syncLastErrorSummary = "operation failed; raw error details are withheld (see resource conditions and events)"

func newSyncResource(name string, generation, observedGeneration int64, conditions []metav1.Condition, lastError, phase string) SyncResourceView {
	lastErrorSummary := ""
	if strings.TrimSpace(lastError) != "" {
		lastErrorSummary = syncLastErrorSummary
	}
	return SyncResourceView{
		Name:               name,
		Generation:         generation,
		ObservedGeneration: observedGeneration,
		Freshness:          FreshnessFor(generation, observedGeneration),
		Conditions:         convertConditions(conditions),
		LastError:          lastErrorSummary,
		Phase:              phase,
	}
}

func finishSyncKind(kind string, resources []SyncResourceView, observation Observation) SyncKindView {
	sort.Slice(resources, func(i, j int) bool { return resources[i].Name < resources[j].Name })
	return SyncKindView{Kind: kind, Observation: observation, Resources: resources}
}

func syncListObservation(source string, collectedAt metav1.Time) Observation {
	return Observation{
		Category:     "synchronization",
		Source:       source,
		ObservedAt:   &collectedAt,
		Freshness:    FreshnessCurrent,
		Availability: AvailabilityAvailable,
	}
}

func syncErrorKind(kind, source string, err error) SyncKindView {
	return SyncKindView{Kind: kind, Observation: errorObservation("synchronization", source, err)}
}

func syncResources[T any](items []T, home string, ref func(*T) string, convert func(*T) SyncResourceView) []SyncResourceView {
	resources := make([]SyncResourceView, 0, len(items))
	for i := range items {
		item := &items[i]
		if ref(item) == home {
			resources = append(resources, convert(item))
		}
	}
	return resources
}

func collectSync(ctx context.Context, reader client.Reader, namespace, home string, collectedAt metav1.Time) []SyncKindView {
	var kinds []SyncKindView
	listOptions := []client.ListOption{client.InNamespace(namespace)}

	configs := &hav1.HomeAssistantConfigurationList{}
	if err := reader.List(ctx, configs, listOptions...); err != nil {
		kinds = append(kinds, syncErrorKind("HomeAssistantConfiguration", "HomeAssistantConfiguration list", err))
	} else {
		resources := syncResources(configs.Items, home,
			func(item *hav1.HomeAssistantConfiguration) string { return item.Spec.HomeAssistantRef.Name },
			func(item *hav1.HomeAssistantConfiguration) SyncResourceView {
				return newSyncResource(item.Name, item.Generation, item.Status.ObservedGeneration, item.Status.Conditions, item.Status.LastError, "")
			})
		kinds = append(kinds, finishSyncKind("HomeAssistantConfiguration", resources, syncListObservation("HomeAssistantConfiguration list", collectedAt)))
	}

	secrets := &hav1.HomeAssistantSecretsList{}
	if err := reader.List(ctx, secrets, listOptions...); err != nil {
		kinds = append(kinds, syncErrorKind("HomeAssistantSecrets", "HomeAssistantSecrets list", err))
	} else {
		resources := syncResources(secrets.Items, home,
			func(item *hav1.HomeAssistantSecrets) string { return item.Spec.HomeAssistantRef.Name },
			func(item *hav1.HomeAssistantSecrets) SyncResourceView {
				return newSyncResource(item.Name, item.Generation, item.Status.ObservedGeneration, item.Status.Conditions, item.Status.LastError, "")
			})
		kinds = append(kinds, finishSyncKind("HomeAssistantSecrets", resources, syncListObservation("HomeAssistantSecrets list", collectedAt)))
	}

	automations := &hav1.HomeAssistantAutomationList{}
	if err := reader.List(ctx, automations, listOptions...); err != nil {
		kinds = append(kinds, syncErrorKind("HomeAssistantAutomation", "HomeAssistantAutomation list", err))
	} else {
		resources := syncResources(automations.Items, home,
			func(item *hav1.HomeAssistantAutomation) string { return item.Spec.HomeAssistantRef.Name },
			func(item *hav1.HomeAssistantAutomation) SyncResourceView {
				return newSyncResource(item.Name, item.Generation, item.Status.ObservedGeneration, item.Status.Conditions, item.Status.LastError, "")
			})
		kinds = append(kinds, finishSyncKind("HomeAssistantAutomation", resources, syncListObservation("HomeAssistantAutomation list", collectedAt)))
	}

	scenes := &hav1.HomeAssistantSceneList{}
	if err := reader.List(ctx, scenes, listOptions...); err != nil {
		kinds = append(kinds, syncErrorKind("HomeAssistantScene", "HomeAssistantScene list", err))
	} else {
		resources := syncResources(scenes.Items, home,
			func(item *hav1.HomeAssistantScene) string { return item.Spec.HomeAssistantRef.Name },
			func(item *hav1.HomeAssistantScene) SyncResourceView {
				return newSyncResource(item.Name, item.Generation, item.Status.ObservedGeneration, item.Status.Conditions, item.Status.LastError, "")
			})
		kinds = append(kinds, finishSyncKind("HomeAssistantScene", resources, syncListObservation("HomeAssistantScene list", collectedAt)))
	}

	scripts := &hav1.HomeAssistantScriptList{}
	if err := reader.List(ctx, scripts, listOptions...); err != nil {
		kinds = append(kinds, syncErrorKind("HomeAssistantScript", "HomeAssistantScript list", err))
	} else {
		resources := syncResources(scripts.Items, home,
			func(item *hav1.HomeAssistantScript) string { return item.Spec.HomeAssistantRef.Name },
			func(item *hav1.HomeAssistantScript) SyncResourceView {
				return newSyncResource(item.Name, item.Generation, item.Status.ObservedGeneration, item.Status.Conditions, item.Status.LastError, "")
			})
		kinds = append(kinds, finishSyncKind("HomeAssistantScript", resources, syncListObservation("HomeAssistantScript list", collectedAt)))
	}

	integrations := &hav1.HomeAssistantIntegrationList{}
	if err := reader.List(ctx, integrations, listOptions...); err != nil {
		kinds = append(kinds, syncErrorKind("HomeAssistantIntegration", "HomeAssistantIntegration list", err))
	} else {
		resources := syncResources(integrations.Items, home,
			func(item *hav1.HomeAssistantIntegration) string { return item.Spec.HomeAssistantRef.Name },
			func(item *hav1.HomeAssistantIntegration) SyncResourceView {
				return newSyncResource(item.Name, item.Generation, item.Status.ObservedGeneration, item.Status.Conditions, item.Status.LastError, "")
			})
		kinds = append(kinds, finishSyncKind("HomeAssistantIntegration", resources, syncListObservation("HomeAssistantIntegration list", collectedAt)))
	}

	areas := &hav1.HomeAssistantAreaList{}
	if err := reader.List(ctx, areas, listOptions...); err != nil {
		kinds = append(kinds, syncErrorKind("HomeAssistantArea", "HomeAssistantArea list", err))
	} else {
		resources := syncResources(areas.Items, home,
			func(item *hav1.HomeAssistantArea) string { return item.Spec.HomeAssistantRef.Name },
			func(item *hav1.HomeAssistantArea) SyncResourceView {
				return newSyncResource(item.Name, item.Generation, item.Status.ObservedGeneration, item.Status.Conditions, item.Status.LastError, "")
			})
		kinds = append(kinds, finishSyncKind("HomeAssistantArea", resources, syncListObservation("HomeAssistantArea list", collectedAt)))
	}

	floors := &hav1.HomeAssistantFloorList{}
	if err := reader.List(ctx, floors, listOptions...); err != nil {
		kinds = append(kinds, syncErrorKind("HomeAssistantFloor", "HomeAssistantFloor list", err))
	} else {
		resources := syncResources(floors.Items, home,
			func(item *hav1.HomeAssistantFloor) string { return item.Spec.HomeAssistantRef.Name },
			func(item *hav1.HomeAssistantFloor) SyncResourceView {
				return newSyncResource(item.Name, item.Generation, item.Status.ObservedGeneration, item.Status.Conditions, item.Status.LastError, "")
			})
		kinds = append(kinds, finishSyncKind("HomeAssistantFloor", resources, syncListObservation("HomeAssistantFloor list", collectedAt)))
	}

	labels := &hav1.HomeAssistantLabelList{}
	if err := reader.List(ctx, labels, listOptions...); err != nil {
		kinds = append(kinds, syncErrorKind("HomeAssistantLabel", "HomeAssistantLabel list", err))
	} else {
		resources := syncResources(labels.Items, home,
			func(item *hav1.HomeAssistantLabel) string { return item.Spec.HomeAssistantRef.Name },
			func(item *hav1.HomeAssistantLabel) SyncResourceView {
				return newSyncResource(item.Name, item.Generation, item.Status.ObservedGeneration, item.Status.Conditions, item.Status.LastError, "")
			})
		kinds = append(kinds, finishSyncKind("HomeAssistantLabel", resources, syncListObservation("HomeAssistantLabel list", collectedAt)))
	}

	repositories := &hav1.HomeAssistantCommunityRepositoryList{}
	if err := reader.List(ctx, repositories, listOptions...); err != nil {
		kinds = append(kinds, syncErrorKind("HomeAssistantCommunityRepository", "HomeAssistantCommunityRepository list", err))
	} else {
		resources := syncResources(repositories.Items, home,
			func(item *hav1.HomeAssistantCommunityRepository) string { return item.Spec.HomeAssistantRef.Name },
			func(item *hav1.HomeAssistantCommunityRepository) SyncResourceView {
				return newSyncResource(item.Name, item.Generation, item.Status.ObservedGeneration, item.Status.Conditions, item.Status.LastError, string(item.Status.Phase))
			})
		kinds = append(kinds, finishSyncKind("HomeAssistantCommunityRepository", resources, syncListObservation("HomeAssistantCommunityRepository list", collectedAt)))
	}

	return kinds
}
