package controller

import (
	"context"
	"errors"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
)

type failingStatusClient struct {
	client.Client
}

func (f failingStatusClient) Status() client.SubResourceWriter {
	return failingStatusWriter{}
}

type failingStatusWriter struct{}

func (failingStatusWriter) Create(context.Context, client.Object, client.Object, ...client.SubResourceCreateOption) error {
	return errors.New("status write denied")
}

func (failingStatusWriter) Update(context.Context, client.Object, ...client.SubResourceUpdateOption) error {
	return errors.New("status write denied")
}

func (failingStatusWriter) Patch(context.Context, client.Object, client.Patch, ...client.SubResourcePatchOption) error {
	return errors.New("status write denied")
}

func (failingStatusWriter) Apply(context.Context, runtime.ApplyConfiguration, ...client.SubResourceApplyOption) error {
	return errors.New("status write denied")
}

// TestConditionRecoveryIsIdempotent covers the rule that repeating an identical
// evaluation does not rewrite status and that recovery clears transient signals.
func TestConditionRecoveryIsIdempotent(t *testing.T) {
	conditions := []metav1.Condition{}
	setReadyTransition(&conditions, metav1.ConditionFalse, reasonDependencyPending, "waiting", 7)
	setReconcilingTransition(&conditions, true, "waiting", 7)
	setDegradedTransition(&conditions, false, reasonAsExpected, "waiting", 7)

	if setReadyTransition(&conditions, metav1.ConditionFalse, reasonDependencyPending, "waiting", 7) {
		t.Fatal("identical evaluation must not report a change")
	}
	if setReconcilingTransition(&conditions, true, "waiting", 7) {
		t.Fatal("identical reconciling evaluation must not report a change")
	}

	// Recovery: dependency arrives, Ready=True, Reconciling=False.
	if !setReadyTransition(&conditions, metav1.ConditionTrue, "ResourceReady", "resource is ready", 7) {
		t.Fatal("recovery must report a change")
	}
	if !setReconcilingTransition(&conditions, false, "resource is ready", 7) {
		t.Fatal("recovery must clear Reconciling")
	}
	if got := findCondition(conditions, conditionTypeReconciling); got.Status != metav1.ConditionFalse || got.Reason != reasonAsExpected {
		t.Fatalf("Reconciling was not cleared: %#v", got)
	}

	// A previous failure must be cleared when the resource recovers.
	setDegradedTransition(&conditions, true, "ReloadFailed", "reload failed", 7)
	if got := findCondition(conditions, conditionDegraded); got.Status != metav1.ConditionTrue {
		t.Fatalf("Degraded was not set: %#v", got)
	}
	setDegradedTransition(&conditions, false, reasonAsExpected, "resource is ready", 7)
	if got := findCondition(conditions, conditionDegraded); got.Status != metav1.ConditionFalse ||
		got.Reason != reasonAsExpected {
		t.Fatalf("Degraded was not cleared after recovery: %#v", got)
	}
}

// TestStatusWriteFailureIsReported ensures a rejected status write is surfaced
// to the caller instead of being silently treated as confirmed state.
func TestStatusWriteFailureIsReported(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	stored := &hav1.HomeAssistantLabel{
		ObjectMeta: metav1.ObjectMeta{Name: "label", Namespace: "default", Generation: 2},
	}
	base := fake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&hav1.HomeAssistantLabel{}).
		WithObjects(stored).
		Build()

	reconciler := &HomeAssistantLabelReconciler{Client: failingStatusClient{Client: base}, Scheme: scheme}
	label := &hav1.HomeAssistantLabel{ObjectMeta: metav1.ObjectMeta{Name: "label", Namespace: "default", Generation: 2}}
	if _, err := reconciler.setCondition(context.Background(), label, metav1.ConditionTrue, reasonLabelReady,
		"Label configured in Home Assistant", 0); err == nil {
		t.Fatal("a rejected status write must be returned to the caller")
	}

	reloaded := &hav1.HomeAssistantLabel{}
	if err := base.Get(context.Background(), client.ObjectKeyFromObject(stored), reloaded); err != nil {
		t.Fatal(err)
	}
	if len(reloaded.Status.Conditions) != 0 {
		t.Fatalf("status must not be treated as written after a failure: %#v", reloaded.Status.Conditions)
	}
}

// TestWaitingReasonIsNotDegraded distinguishes dependency waiting from a real
// failure for the metrics/alerts contract.
func TestWaitingReasonIsNotDegraded(t *testing.T) {
	for _, reason := range []string{"HANotReady", "HomeAssistantNotReady", "HomeAssistantNotFound", "TokenNotAvailable", "FloorNotFound", "DependencyPending"} {
		if !isWaitingReason(reason) {
			t.Fatalf("%q must be classified as waiting", reason)
		}
	}
	for _, reason := range []string{"LabelFailed", "DashboardWriteFailed", "ReconciliationFailed", "InvalidConfiguration"} {
		if isWaitingReason(reason) {
			t.Fatalf("%q must not be classified as waiting", reason)
		}
	}
}
