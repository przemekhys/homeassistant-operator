package controller

import (
	"context"
	"testing"

	ha "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestVerificationProjectionIsPinnedOwnedAndImmutable(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := ha.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	op := &ha.HomeAssistantMigration{ObjectMeta: metav1.ObjectMeta{Name: "operation", Namespace: "home", UID: "operation-uid"},
		Spec: ha.HomeAssistantMigrationSpec{TargetVerificationCredential: &ha.MigrationSecretIdentity{Name: "target", Key: "access", UID: "secret-uid", ResourceVersion: "1"}}}
	source := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "target", Namespace: "home", UID: "secret-uid", ResourceVersion: "1"},
		Data: map[string][]byte{"access": []byte("target-token"), "unused": []byte("other")}}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(op, source).Build()
	r := &HomeAssistantReconciler{Client: kube, APIReader: kube, Scheme: scheme}
	name, err := r.ensureVerificationProjection(context.Background(), op)
	if err != nil {
		t.Fatal(err)
	}
	projection := &corev1.Secret{}
	if err := kube.Get(context.Background(), client.ObjectKey{Namespace: op.Namespace, Name: name}, projection); err != nil {
		t.Fatal(err)
	}
	if projection.Immutable == nil || !*projection.Immutable || len(projection.Data) != 1 || string(projection.Data["token"]) != "target-token" ||
		metav1.GetControllerOf(projection) == nil || metav1.GetControllerOf(projection).UID != op.UID {
		t.Fatal("projection must be immutable, owned, and contain only the target token")
	}
	if _, err := r.ensureVerificationProjection(context.Background(), op); err != nil {
		t.Fatalf("idempotent projection rejected: %v", err)
	}
	stale := op.DeepCopy()
	stale.Spec.TargetVerificationCredential.UID = "replacement"
	if _, err := r.ensureVerificationProjection(context.Background(), stale); err == nil {
		t.Fatal("replaced target token identity accepted")
	}
}
