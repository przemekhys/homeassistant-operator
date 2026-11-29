package controller

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
)

func readyCondition(generation int64) metav1.Condition {
	return metav1.Condition{
		Type:               conditionTypeReady,
		Status:             metav1.ConditionTrue,
		Reason:             "ResourceReady",
		Message:            "ready",
		ObservedGeneration: generation,
	}
}

// seededManagedKinds creates one instance of every managed kind with a current
// Ready condition, mirroring what US1 writes to status.
func seededManagedKinds() []client.Object {
	generation := int64(3)
	objectMeta := func(name string) metav1.ObjectMeta {
		return metav1.ObjectMeta{Name: name, Namespace: "default", Generation: generation}
	}
	return []client.Object{
		&hav1.HomeAssistant{ObjectMeta: objectMeta("home"), Status: hav1.HomeAssistantStatus{Conditions: []metav1.Condition{readyCondition(generation)}}},
		&hav1.HomeAssistantConfiguration{ObjectMeta: objectMeta("config"), Status: hav1.HomeAssistantConfigurationStatus{Conditions: []metav1.Condition{readyCondition(generation)}}},
		&hav1.HomeAssistantSecrets{ObjectMeta: objectMeta("secrets"), Status: hav1.HomeAssistantSecretsStatus{Conditions: []metav1.Condition{readyCondition(generation)}}},
		&hav1.HomeAssistantAutomation{ObjectMeta: objectMeta("automation"), Status: hav1.HomeAssistantAutomationStatus{Conditions: []metav1.Condition{readyCondition(generation)}}},
		&hav1.HomeAssistantScene{ObjectMeta: objectMeta("scene"), Status: hav1.HomeAssistantSceneStatus{Conditions: []metav1.Condition{readyCondition(generation)}}},
		&hav1.HomeAssistantScript{ObjectMeta: objectMeta("script"), Status: hav1.HomeAssistantScriptStatus{Conditions: []metav1.Condition{readyCondition(generation)}}},
		&hav1.HomeAssistantIntegration{ObjectMeta: objectMeta("integration"), Status: hav1.HomeAssistantIntegrationStatus{Conditions: []metav1.Condition{readyCondition(generation)}}},
		&hav1.HomeAssistantFloor{ObjectMeta: objectMeta("floor"), Status: hav1.HomeAssistantFloorStatus{Conditions: []metav1.Condition{readyCondition(generation)}}},
		&hav1.HomeAssistantArea{ObjectMeta: objectMeta("area"), Status: hav1.HomeAssistantAreaStatus{Conditions: []metav1.Condition{readyCondition(generation)}}},
		&hav1.HomeAssistantLabel{ObjectMeta: objectMeta("label"), Status: hav1.HomeAssistantLabelStatus{Conditions: []metav1.Condition{readyCondition(generation)}}},
		&hav1.HomeAssistantCommunityRepository{ObjectMeta: objectMeta("repo"), Status: hav1.HomeAssistantCommunityRepositoryStatus{Conditions: []metav1.Condition{readyCondition(generation)}}},
		&hav1alpha1.HomeAssistantDashboard{ObjectMeta: objectMeta("dashboard"), Status: hav1alpha1.HomeAssistantDashboardStatus{Conditions: []metav1.Condition{readyCondition(generation)}}},
		&hav1alpha1.HomeAssistantMigration{ObjectMeta: objectMeta("migration"), Status: hav1alpha1.HomeAssistantMigrationStatus{Conditions: []metav1.Condition{readyCondition(generation)}}},
	}
}

func observerScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := hav1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := hav1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	return scheme
}

func TestResourceObserverSynchronizesAllManagedKinds(t *testing.T) {
	kube := fake.NewClientBuilder().WithScheme(observerScheme(t)).WithObjects(seededManagedKinds()...).Build()
	observer := newResourceConditionObserver()
	observer.setReader(kube)
	if err := observer.refresh(context.Background()); err != nil {
		t.Fatal(err)
	}

	expected := map[string]string{
		"HomeAssistant": "home", "HomeAssistantConfiguration": "config",
		"HomeAssistantSecrets": "secrets", "HomeAssistantAutomation": "automation",
		"HomeAssistantScene": "scene", "HomeAssistantScript": "script",
		"HomeAssistantIntegration": "integration", "HomeAssistantFloor": "floor",
		"HomeAssistantArea": "area", "HomeAssistantLabel": "label",
		"HomeAssistantCommunityRepository": "repo", "HomeAssistantDashboard": "dashboard",
		"HomeAssistantMigration": "migration",
	}
	for kind, name := range expected {
		values, ok := observer.conditionsFor(kind, "default", name)
		if !ok {
			t.Fatalf("%s was not synchronized", kind)
		}
		if len(values) != 1 || values[0].condition != conditionTypeReady || values[0].status != conditionStatusTrue {
			t.Fatalf("%s: unexpected condition values %#v", kind, values)
		}
	}
	observer.mu.RLock()
	synced := observer.snapshot.synced
	count := len(observer.snapshot.resources)
	observer.mu.RUnlock()
	if !synced || count != len(expected) {
		t.Fatalf("expected a synced snapshot of %d resources, got synced=%v count=%d", len(expected), synced, count)
	}
}

func TestResourceObserverRemovesDeletedAndRecreatedResources(t *testing.T) {
	kube := fake.NewClientBuilder().WithScheme(observerScheme(t)).WithObjects(seededManagedKinds()...).Build()
	observer := newResourceConditionObserver()
	observer.setReader(kube)
	if err := observer.refresh(context.Background()); err != nil {
		t.Fatal(err)
	}

	label := &hav1.HomeAssistantLabel{ObjectMeta: metav1.ObjectMeta{Name: "label", Namespace: "default"}}
	if err := kube.Delete(context.Background(), label); err != nil {
		t.Fatal(err)
	}
	if err := observer.refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := observer.conditionsFor("HomeAssistantLabel", "default", "label"); ok {
		t.Fatal("deleted resource must not keep emitting series")
	}

	recreated := &hav1.HomeAssistantLabel{
		ObjectMeta: metav1.ObjectMeta{Name: "label", Namespace: "default", Generation: 1},
		Status:     hav1.HomeAssistantLabelStatus{Conditions: []metav1.Condition{readyCondition(1)}},
	}
	if err := kube.Create(context.Background(), recreated); err != nil {
		t.Fatal(err)
	}
	if err := observer.refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	values, ok := observer.conditionsFor("HomeAssistantLabel", "default", "label")
	if !ok || len(values) != 1 || values[0].status != conditionStatusTrue {
		t.Fatalf("recreated resource was not rebuilt: %#v ok=%v", values, ok)
	}
}

type failingReader struct{ err error }

func (f failingReader) Get(context.Context, client.ObjectKey, client.Object, ...client.GetOption) error {
	return f.err
}

func (f failingReader) List(context.Context, client.ObjectList, ...client.ListOption) error {
	return f.err
}

func TestResourceObserverClearsSnapshotOnListFailure(t *testing.T) {
	kube := fake.NewClientBuilder().WithScheme(observerScheme(t)).WithObjects(seededManagedKinds()...).Build()
	observer := newResourceConditionObserver()
	observer.setReader(kube)
	if err := observer.refresh(context.Background()); err != nil {
		t.Fatal(err)
	}

	observer.setReader(failingReader{err: errors.New("cache unavailable")})
	if err := observer.refresh(context.Background()); err == nil {
		t.Fatal("expected a list failure")
	}
	observer.mu.RLock()
	snapshot := observer.snapshot
	observer.mu.RUnlock()
	if snapshot.synced {
		t.Fatal("a failed refresh must mark the observer unsynchronized")
	}
	if len(snapshot.resources) != 0 {
		t.Fatal("a failed refresh must not publish a partially green snapshot")
	}
}

// recordingReader records whether list calls were namespace-scoped. WATCH_NAMESPACES
// is enforced by the manager cache; the observer must not add its own filter.
type recordingReader struct {
	client.Reader
	mu            sync.Mutex
	unscopedCalls int
	totalCalls    int
}

func (r *recordingReader) List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
	r.mu.Lock()
	r.totalCalls++
	listOptions := &client.ListOptions{}
	for _, option := range opts {
		option.ApplyToList(listOptions)
	}
	if listOptions.Namespace == "" {
		r.unscopedCalls++
	}
	r.mu.Unlock()
	return r.Reader.List(ctx, list, opts...)
}

func TestResourceObserverRespectsCacheScope(t *testing.T) {
	kube := fake.NewClientBuilder().WithScheme(observerScheme(t)).WithObjects(seededManagedKinds()...).Build()
	reader := &recordingReader{Reader: kube}
	observer := newResourceConditionObserver()
	observer.setReader(reader)
	if err := observer.refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	reader.mu.Lock()
	defer reader.mu.Unlock()
	if reader.totalCalls != 13 || reader.unscopedCalls != 13 {
		t.Fatalf("observer must rely on the configured cache scope: total=%d unscoped=%d",
			reader.totalCalls, reader.unscopedCalls)
	}
}

func TestResourceObserverRestartRebuildsSnapshot(t *testing.T) {
	kube := fake.NewClientBuilder().WithScheme(observerScheme(t)).WithObjects(seededManagedKinds()...).Build()

	before := newResourceConditionObserver()
	before.setReader(kube)
	if err := before.refresh(context.Background()); err != nil {
		t.Fatal(err)
	}

	// A restarted process starts with an empty in-memory snapshot.
	after := newResourceConditionObserver()
	if _, ok := after.conditionsFor("HomeAssistant", "default", "home"); ok {
		t.Fatal("a fresh observer must not publish from previous process state")
	}
	after.setReader(kube)
	if err := after.refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if values, ok := after.conditionsFor("HomeAssistant", "default", "home"); !ok || len(values) != 1 {
		t.Fatal("restart must rebuild the snapshot from the cache")
	}
}

func TestResourceObserverRunsIndependentlyOfLeaderElection(t *testing.T) {
	observer := newResourceConditionObserver()
	if observer.NeedLeaderElection() {
		t.Fatal("condition metrics must be collected on every replica")
	}
}

func TestResourceObserverConcurrentScrape(t *testing.T) {
	kube := fake.NewClientBuilder().WithScheme(observerScheme(t)).WithObjects(seededManagedKinds()...).Build()
	observer := newResourceConditionObserver()
	observer.setReader(kube)
	if err := observer.refresh(context.Background()); err != nil {
		t.Fatal(err)
	}

	var wait sync.WaitGroup
	for i := 0; i < 8; i++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			ch := make(chan prometheus.Metric, 1024)
			observer.Collect(ch)
			close(ch)
			for range ch {
			}
		}()
	}
	wait.Add(1)
	go func() {
		defer wait.Done()
		_ = observer.refresh(context.Background())
	}()
	wait.Wait()
}
