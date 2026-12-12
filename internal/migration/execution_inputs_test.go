package migration

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
)

func TestReadExecutionInputsRequiresExactOperationAndSecretIdentity(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := hav1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	op := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: "home", UID: "op", ResourceVersion: "7"},
		Spec: hav1alpha1.HomeAssistantMigrationSpec{
			SourceTokenSecretRef: &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: "source"}, Key: "token"},
			RecoveryKeySecretRef: &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: "recovery"}, Key: "key"},
		},
	}
	source := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "source", Namespace: "home", UID: "source-uid", ResourceVersion: "1"}, Data: map[string][]byte{"token": []byte("value")}}
	recovery := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "recovery", Namespace: "home", UID: "recovery-uid", ResourceVersion: "2"}, Data: map[string][]byte{"key": []byte("value")}}
	reader := fake.NewClientBuilder().WithScheme(scheme).WithObjects(op, source, recovery).Build()
	got, err := ReadExecutionInputs(context.Background(), reader, types.NamespacedName{Namespace: "home", Name: "migration"}, "op", "7")
	if err != nil {
		t.Fatal(err)
	}
	if got.SourceToken.UID != "source-uid" || got.RecoveryKey.ResourceVersion != "2" {
		t.Fatalf("unexpected identities: %#v", got)
	}
	if _, err := ReadExecutionInputs(context.Background(), reader, types.NamespacedName{Namespace: "home", Name: "migration"}, "other", "7"); err == nil {
		t.Fatal("changed UID accepted")
	}
}
