/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package controller

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
)

const (
	resourceConditionMetricName = "homeassistant_operator_resource_condition"
	resourceObserverSyncedName  = "homeassistant_operator_resource_observer_synced"
	resourceConditionSyncPeriod = 15 * time.Second
	conditionStatusTrue         = "true"
	conditionStatusFalse        = "false"
	conditionStatusUnknown      = "unknown"
	conditionStatusLabel        = "status"
	metricLabelKind             = "kind"
	metricLabelNamespace        = "namespace"
	metricLabelName             = "name"
	metricLabelCondition        = "condition"
	metricLabelIntegration      = "integration"
)

// conditionStatusValues is the stable one-hot order used for every condition.
var conditionStatusValues = []string{conditionStatusTrue, conditionStatusFalse, conditionStatusUnknown}

// resourceKey identifies one managed resource in the metrics snapshot.
type resourceKey struct {
	kind      string
	namespace string
	name      string
}

// conditionValue is a single condition type/value pair derived from stored
// status. conditions only uses metav1.Condition as the source of truth.
type conditionValue struct {
	condition string
	status    string
}

// integrationValue is a validated observation for one Home Assistant instance.
type integrationValue struct {
	declared []string
	missing  []string
}

// resourceConditionsSnapshot is the immutable view published on scrape. It is
// replaced atomically so a scrape never observes a partially refreshed set.
type resourceConditionsSnapshot struct {
	resources    map[resourceKey][]conditionValue
	counts       map[string]int
	readiness    map[resourceKey]bool
	integrations map[resourceKey]integrationValue
	synced       bool
}

// resourceConditionObserver periodically materializes a snapshot from the
// manager cache. It never reads the API server on scrape and runs on every
// replica independently of leader election.
type resourceConditionObserver struct {
	descCondition   *prometheus.Desc
	descSynced      *prometheus.Desc
	descReady       *prometheus.Desc
	descIntegration *prometheus.Desc
	descManaged     *prometheus.Desc

	mu       sync.RWMutex
	reader   client.Reader
	snapshot resourceConditionsSnapshot
}

func newResourceConditionObserver() *resourceConditionObserver {
	return &resourceConditionObserver{
		descCondition: prometheus.NewDesc(
			resourceConditionMetricName,
			"One-hot value of a resource status condition (1 for the current value, 0 for the other two).",
			[]string{metricLabelKind, metricLabelNamespace, metricLabelName, metricLabelCondition, conditionStatusLabel},
			nil,
		),
		descSynced: prometheus.NewDesc(
			resourceObserverSyncedName,
			"1 after a complete condition snapshot of every managed kind was observed from the cache, otherwise 0.",
			nil,
			nil,
		),
		descReady: prometheus.NewDesc(
			homeAssistantReadyMetricName,
			"Projection of the HomeAssistant Ready condition for the current generation (1 ready, 0 not ready; no series when unknown).",
			[]string{metricLabelNamespace, metricLabelName},
			nil,
		),
		descIntegration: prometheus.NewDesc(
			integrationLoadedMetricName,
			"Whether a top-level integration domain declared in configuration.yaml was loaded in the last successful running-state observation (1 loaded, 0 missing; no series when unavailable).",
			[]string{metricLabelNamespace, metricLabelName, metricLabelIntegration},
			nil,
		),
		descManaged: prometheus.NewDesc(
			managedResourcesMetricName,
			"Number of managed custom resources observed per kind in the last complete snapshot.",
			[]string{metricLabelKind},
			nil,
		),
		snapshot: resourceConditionsSnapshot{
			resources:    map[resourceKey][]conditionValue{},
			counts:       map[string]int{},
			readiness:    map[resourceKey]bool{},
			integrations: map[resourceKey]integrationValue{},
		},
	}
}

// Describe implements prometheus.Collector.
func (o *resourceConditionObserver) Describe(ch chan<- *prometheus.Desc) {
	ch <- o.descCondition
	ch <- o.descSynced
	ch <- o.descReady
	ch <- o.descIntegration
	ch <- o.descManaged
}

// Collect implements prometheus.Collector from the last complete snapshot only.
func (o *resourceConditionObserver) Collect(ch chan<- prometheus.Metric) {
	o.mu.RLock()
	snapshot := o.snapshot
	o.mu.RUnlock()

	for key, conditions := range snapshot.resources {
		for _, condition := range conditions {
			for _, status := range conditionStatusValues {
				value := 0.0
				if condition.status == status {
					value = 1
				}
				ch <- prometheus.MustNewConstMetric(
					o.descCondition,
					prometheus.GaugeValue,
					value,
					key.kind, key.namespace, key.name, condition.condition, status,
				)
			}
		}
	}

	synced := 0.0
	if snapshot.synced {
		synced = 1
		for key, ready := range snapshot.readiness {
			value := 0.0
			if ready {
				value = 1
			}
			ch <- prometheus.MustNewConstMetric(
				o.descReady, prometheus.GaugeValue, value, key.namespace, key.name,
			)
		}
		for key, observation := range snapshot.integrations {
			missing := make(map[string]struct{}, len(observation.missing))
			for _, domain := range observation.missing {
				missing[domain] = struct{}{}
			}
			for _, domain := range observation.declared {
				value := 1.0
				if _, absent := missing[domain]; absent {
					value = 0
				}
				ch <- prometheus.MustNewConstMetric(
					o.descIntegration, prometheus.GaugeValue, value, key.namespace, key.name, domain,
				)
			}
		}
		for _, kind := range managedResourceKinds {
			ch <- prometheus.MustNewConstMetric(
				o.descManaged, prometheus.GaugeValue, float64(snapshot.counts[kind]), kind,
			)
		}
	}

	ch <- prometheus.MustNewConstMetric(o.descSynced, prometheus.GaugeValue, synced)
}

// NeedLeaderElection keeps the observer running on every replica; metrics must
// not depend on a single leader's local writes.
func (o *resourceConditionObserver) NeedLeaderElection() bool { return false }

// Start implements manager.Runnable. The first refresh happens before the
// ticker so that a process started after a restart publishes current state as
// soon as the cache is synchronized.
func (o *resourceConditionObserver) Start(ctx context.Context) error {
	log := logf.FromContext(ctx)
	if err := o.refresh(ctx); err != nil {
		log.Error(err, "Initial resource condition snapshot failed")
	}
	ticker := time.NewTicker(resourceConditionSyncPeriod)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if err := o.refresh(ctx); err != nil {
				log.Error(err, "Resource condition snapshot refresh failed")
			}
		}
	}
}

// refresh lists every managed kind from the cache. Any list failure marks the
// whole snapshot unsynchronized and clears it: partial data must never look
// healthy.
func (o *resourceConditionObserver) refresh(ctx context.Context) error {
	o.mu.RLock()
	reader := o.reader
	o.mu.RUnlock()
	if reader == nil {
		o.publish(emptyResourceConditionsSnapshot())
		return nil
	}

	snapshot := emptyResourceConditionsSnapshot()
	resources := snapshot.resources
	counts := snapshot.counts
	readiness := snapshot.readiness
	integrations := snapshot.integrations

	list := func(kind string, objectList client.ObjectList, extract func() []conditionedResource) error {
		if err := reader.List(ctx, objectList); err != nil {
			return err
		}
		items := extract()
		if haList, ok := objectList.(*hav1.HomeAssistantList); ok {
			for i := range items {
				items[i].integration = haList.Items[i].Status.IntegrationObservation
				items[i].dedicatedAccount = dedicatedOperatorAccount(&haList.Items[i])
			}
		}
		counts[kind] = len(items)
		for _, resource := range items {
			key := resourceKey{kind: kind, namespace: resource.namespace, name: resource.name}
			values := conditionValues(resource.conditions, resource.generation)
			if kind == "HomeAssistant" {
				ready, known := homeAssistantReadiness(resource)
				if known {
					readiness[key] = ready
				}
				if known && ready {
					if observation, ok := validIntegrationObservation(ctx, reader, resource); ok {
						integrations[key] = observation
					}
				}
				if _, valid := integrations[key]; !valid {
					values = markConditionUnknown(values, conditionTypeIntegrationsReady)
				}
			}
			resources[key] = values
		}
		return nil
	}

	for _, source := range managedConditionSources() {
		if err := list(source.kind, source.list, source.extract); err != nil {
			o.publish(emptyResourceConditionsSnapshot())
			return err
		}
	}

	snapshot.synced = true
	o.publish(snapshot)
	return nil
}

func emptyResourceConditionsSnapshot() resourceConditionsSnapshot {
	return resourceConditionsSnapshot{
		resources:    map[resourceKey][]conditionValue{},
		counts:       map[string]int{},
		readiness:    map[resourceKey]bool{},
		integrations: map[resourceKey]integrationValue{},
	}
}

// validIntegrationObservation publishes an observation only while it matches
// the current configuration.yaml content and Home Assistant generation.
func validIntegrationObservation(
	ctx context.Context, reader client.Reader, resource conditionedResource,
) (integrationValue, bool) {
	observation := resource.integration
	if observation == nil || observation.ObservedGeneration != resource.generation {
		return integrationValue{}, false
	}
	if resource.dedicatedAccount {
		credential := findCondition(resource.conditions, conditionOperatorCredentialReady)
		if credential == nil || credential.ObservedGeneration < resource.generation ||
			credential.Status != metav1.ConditionTrue || credential.Reason != "Verified" {
			return integrationValue{}, false
		}
	}
	pod := &corev1.Pod{}
	if err := reader.Get(ctx, client.ObjectKey{
		Namespace: resource.namespace,
		Name:      resource.name + "-0",
	}, pod); err != nil || observation.PodUID == "" ||
		string(pod.UID) != observation.PodUID || pod.DeletionTimestamp != nil {
		return integrationValue{}, false
	}
	containerID, ok := homeAssistantContainerIdentity(pod)
	if !ok || observation.ContainerID == "" || containerID != observation.ContainerID {
		return integrationValue{}, false
	}
	configMap := &corev1.ConfigMap{}
	if err := reader.Get(ctx, client.ObjectKey{
		Namespace: resource.namespace,
		Name:      resource.name + generatedConfigmapSuffix,
	}, configMap); err != nil {
		return integrationValue{}, false
	}
	content, ok := configMap.Data[configurationYamlKey]
	if !ok || calculateConfigHash(content) != observation.ConfigHash {
		return integrationValue{}, false
	}
	return integrationValue{
		declared: slices.Clone(observation.Declared),
		missing:  slices.Clone(observation.Missing),
	}, true
}

// homeAssistantReadiness projects the stored Ready condition for the current
// generation. A missing, Unknown or stale condition is not published at all;
// absence means unknown, never healthy.
func homeAssistantReadiness(resource conditionedResource) (bool, bool) {
	ready := findCondition(resource.conditions, conditionTypeReady)
	if ready == nil || ready.ObservedGeneration < resource.generation {
		return false, false
	}
	switch ready.Status {
	case metav1.ConditionTrue:
		return true, true
	case metav1.ConditionFalse:
		return false, true
	default:
		return false, false
	}
}

func (o *resourceConditionObserver) publish(snapshot resourceConditionsSnapshot) {
	if snapshot.resources == nil {
		snapshot.resources = map[resourceKey][]conditionValue{}
	}
	if snapshot.counts == nil {
		snapshot.counts = map[string]int{}
	}
	if snapshot.readiness == nil {
		snapshot.readiness = map[resourceKey]bool{}
	}
	if snapshot.integrations == nil {
		snapshot.integrations = map[resourceKey]integrationValue{}
	}
	o.mu.Lock()
	o.snapshot = snapshot
	o.mu.Unlock()
}

// setReader wires the observer to the manager cache (or any client.Reader).
func (o *resourceConditionObserver) setReader(reader client.Reader) {
	o.mu.Lock()
	o.reader = reader
	o.mu.Unlock()
}

// conditionsFor returns the published one-hot values for tests and diagnostics.
//
//nolint:unparam // namespace is part of the lookup key even when current tests use one namespace.
func (o *resourceConditionObserver) conditionsFor(kind, namespace, name string) ([]conditionValue, bool) {
	o.mu.RLock()
	defer o.mu.RUnlock()
	conditions, ok := o.snapshot.resources[resourceKey{kind: kind, namespace: namespace, name: name}]
	synced := o.snapshot.synced
	return conditions, ok && synced
}

// markConditionUnknown downgrades a stored condition projection to unknown when
// its backing evidence is stale; it does not invent a condition that is absent.
func markConditionUnknown(values []conditionValue, condition string) []conditionValue {
	for i := range values {
		if values[i].condition == condition {
			values[i].status = conditionStatusUnknown
		}
	}
	return values
}

// conditionValues maps stored conditions to one-hot exposure. A missing Ready or
// a Ready older than the current generation is exposed as a synthetic Unknown
// Ready only; no other condition type is invented.
func conditionValues(conditions []metav1.Condition, generation int64) []conditionValue {
	ready := findCondition(conditions, conditionTypeReady)
	if ready == nil || ready.ObservedGeneration < generation {
		return []conditionValue{{condition: conditionTypeReady, status: conditionStatusUnknown}}
	}

	values := make([]conditionValue, 0, len(conditions))
	seen := map[string]bool{}
	for _, condition := range conditions {
		if condition.Type == "" || seen[condition.Type] {
			continue
		}
		seen[condition.Type] = true
		values = append(values, conditionValue{condition: condition.Type, status: conditionStatusValue(condition.Status)})
	}
	return values
}

func conditionStatusValue(status metav1.ConditionStatus) string {
	switch status {
	case metav1.ConditionTrue:
		return conditionStatusTrue
	case metav1.ConditionFalse:
		return conditionStatusFalse
	default:
		return conditionStatusUnknown
	}
}

// conditionedResource is a generic view of one managed CR.
type conditionedResource struct {
	namespace        string
	name             string
	generation       int64
	conditions       []metav1.Condition
	integration      *hav1.IntegrationObservation
	dedicatedAccount bool
}

type conditionSource struct {
	kind    string
	list    client.ObjectList
	extract func() []conditionedResource
}

// managedConditionSources enumerates the same 13 kinds registered in cmd/main.go.
func managedConditionSources() []conditionSource {
	homeAssistants := &hav1.HomeAssistantList{}
	configurations := &hav1.HomeAssistantConfigurationList{}
	secrets := &hav1.HomeAssistantSecretsList{}
	automations := &hav1.HomeAssistantAutomationList{}
	scenes := &hav1.HomeAssistantSceneList{}
	scripts := &hav1.HomeAssistantScriptList{}
	integrations := &hav1.HomeAssistantIntegrationList{}
	floors := &hav1.HomeAssistantFloorList{}
	areas := &hav1.HomeAssistantAreaList{}
	labels := &hav1.HomeAssistantLabelList{}
	repositories := &hav1.HomeAssistantCommunityRepositoryList{}
	dashboards := &hav1alpha1.HomeAssistantDashboardList{}
	migrations := &hav1alpha1.HomeAssistantMigrationList{}

	return []conditionSource{
		{"HomeAssistant", homeAssistants, func() []conditionedResource {
			return collectConditioned(len(homeAssistants.Items), func(i int) (string, string, int64, []metav1.Condition) {
				item := homeAssistants.Items[i]
				return item.Namespace, item.Name, item.Generation, item.Status.Conditions
			})
		}},
		{"HomeAssistantConfiguration", configurations, func() []conditionedResource {
			return collectConditioned(len(configurations.Items), func(i int) (string, string, int64, []metav1.Condition) {
				item := configurations.Items[i]
				return item.Namespace, item.Name, item.Generation, item.Status.Conditions
			})
		}},
		{"HomeAssistantSecrets", secrets, func() []conditionedResource {
			return collectConditioned(len(secrets.Items), func(i int) (string, string, int64, []metav1.Condition) {
				item := secrets.Items[i]
				return item.Namespace, item.Name, item.Generation, item.Status.Conditions
			})
		}},
		{"HomeAssistantAutomation", automations, func() []conditionedResource {
			return collectConditioned(len(automations.Items), func(i int) (string, string, int64, []metav1.Condition) {
				item := automations.Items[i]
				return item.Namespace, item.Name, item.Generation, item.Status.Conditions
			})
		}},
		{"HomeAssistantScene", scenes, func() []conditionedResource {
			return collectConditioned(len(scenes.Items), func(i int) (string, string, int64, []metav1.Condition) {
				item := scenes.Items[i]
				return item.Namespace, item.Name, item.Generation, item.Status.Conditions
			})
		}},
		{"HomeAssistantScript", scripts, func() []conditionedResource {
			return collectConditioned(len(scripts.Items), func(i int) (string, string, int64, []metav1.Condition) {
				item := scripts.Items[i]
				return item.Namespace, item.Name, item.Generation, item.Status.Conditions
			})
		}},
		{"HomeAssistantIntegration", integrations, func() []conditionedResource {
			return collectConditioned(len(integrations.Items), func(i int) (string, string, int64, []metav1.Condition) {
				item := integrations.Items[i]
				return item.Namespace, item.Name, item.Generation, item.Status.Conditions
			})
		}},
		{"HomeAssistantFloor", floors, func() []conditionedResource {
			return collectConditioned(len(floors.Items), func(i int) (string, string, int64, []metav1.Condition) {
				item := floors.Items[i]
				return item.Namespace, item.Name, item.Generation, item.Status.Conditions
			})
		}},
		{"HomeAssistantArea", areas, func() []conditionedResource {
			return collectConditioned(len(areas.Items), func(i int) (string, string, int64, []metav1.Condition) {
				item := areas.Items[i]
				return item.Namespace, item.Name, item.Generation, item.Status.Conditions
			})
		}},
		{"HomeAssistantLabel", labels, func() []conditionedResource {
			return collectConditioned(len(labels.Items), func(i int) (string, string, int64, []metav1.Condition) {
				item := labels.Items[i]
				return item.Namespace, item.Name, item.Generation, item.Status.Conditions
			})
		}},
		{"HomeAssistantCommunityRepository", repositories, func() []conditionedResource {
			return collectConditioned(len(repositories.Items), func(i int) (string, string, int64, []metav1.Condition) {
				item := repositories.Items[i]
				return item.Namespace, item.Name, item.Generation, item.Status.Conditions
			})
		}},
		{"HomeAssistantDashboard", dashboards, func() []conditionedResource {
			return collectConditioned(len(dashboards.Items), func(i int) (string, string, int64, []metav1.Condition) {
				item := dashboards.Items[i]
				return item.Namespace, item.Name, item.Generation, item.Status.Conditions
			})
		}},
		{"HomeAssistantMigration", migrations, func() []conditionedResource {
			return collectConditioned(len(migrations.Items), func(i int) (string, string, int64, []metav1.Condition) {
				item := migrations.Items[i]
				return item.Namespace, item.Name, item.Generation, item.Status.Conditions
			})
		}},
	}
}

func collectConditioned(
	count int,
	at func(int) (namespace, name string, generation int64, conditions []metav1.Condition),
) []conditionedResource {
	out := make([]conditionedResource, 0, count)
	for i := 0; i < count; i++ {
		namespace, name, generation, conditions := at(i)
		out = append(out, conditionedResource{
			namespace: namespace, name: name, generation: generation, conditions: conditions,
		})
	}
	return out
}
