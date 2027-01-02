package main

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	"github.com/przemekhys/homeassistant-operator/internal/cli"
)

type testAuth func(ctx context.Context, verb, group, resource, namespace, name string) (bool, error)

func (f testAuth) Can(ctx context.Context, verb, group, resource, namespace, name string) (bool, error) {
	return f(ctx, verb, group, resource, namespace, name)
}

var allowAll = testAuth(func(context.Context, string, string, string, string, string) (bool, error) {
	return true, nil
})

func fakeReader(t *testing.T, objects ...client.Object) client.Reader {
	t.Helper()
	scheme, err := cli.NewScheme()
	if err != nil {
		t.Fatal(err)
	}
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).Build()
}

func factoryFor(reader client.Reader, auth cli.Authorizer) cli.ClientFactory {
	return func(_ context.Context, opts cli.Options) (*cli.Session, error) {
		namespace := opts.Namespace
		if namespace == "" {
			namespace = "test"
		}
		return &cli.Session{
			Client:    &cli.APIClient{Reader: reader, Auth: auth},
			Namespace: namespace,
			Context:   "test-context",
		}, nil
	}
}

func commandHome(name string) *hav1.HomeAssistant {
	observed := metav1.NewTime(metav1.Now().Time)
	return &hav1.HomeAssistant{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "test", UID: types.UID("home-uid"), Generation: 2},
		Spec:       hav1.HomeAssistantSpec{Version: "2026.12.3"},
		Status: hav1.HomeAssistantStatus{
			Phase:              hav1.PhaseRunning,
			Ready:              true,
			Version:            "2026.12.3",
			ObservedGeneration: 2,
			Conditions: []metav1.Condition{
				{Type: "Ready", Status: metav1.ConditionTrue, Reason: "StatefulSetReady", Message: "running", ObservedGeneration: 2},
				{Type: "BackupObservationReady", Status: metav1.ConditionTrue, Reason: "Observed", ObservedGeneration: 2},
			},
			Backup: &hav1.BackupStatus{
				ObservedAt:               &observed,
				LastSuccessfulBackupTime: &observed,
				LastAttempt:              &hav1.BackupAttemptStatus{Source: "HomeAssistant", Outcome: "Succeeded", CompletedAt: &observed},
			},
		},
	}
}

func statusFixture() []client.Object {
	home := commandHome("home")
	home.Spec.Backup = &hav1.BackupSpec{Enabled: true}
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "home-0", Namespace: "test", Labels: map[string]string{
			"app.kubernetes.io/name": "homeassistant", "app.kubernetes.io/instance": "home",
		}},
		Status: corev1.PodStatus{
			Phase:      corev1.PodRunning,
			Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
		},
	}
	pvc := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: "home-data", Namespace: "test", Labels: map[string]string{
			"app.kubernetes.io/name": "homeassistant", "app.kubernetes.io/instance": "home",
		}},
		Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound},
	}
	return []client.Object{home, pod, pvc}
}

func doctorFixture() []client.Object {
	home := commandHome("home")
	config := &hav1.HomeAssistantConfiguration{
		ObjectMeta: metav1.ObjectMeta{Name: "cfg", Namespace: "test", Generation: 1},
		Spec:       hav1.HomeAssistantConfigurationSpec{HomeAssistantRef: hav1.HomeAssistantReference{Name: "home"}},
		Status: hav1.HomeAssistantConfigurationStatus{
			ObservedGeneration: 1,
			Conditions:         []metav1.Condition{{Type: "Ready", Status: metav1.ConditionTrue, Reason: "ConfigurationGenerated", ObservedGeneration: 1}},
		},
	}
	return []client.Object{home, config}
}
