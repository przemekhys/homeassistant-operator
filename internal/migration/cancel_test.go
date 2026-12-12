package migration

import (
	"context"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
)

func TestCancelOnlySetsCancelRequestedAndIsIdempotent(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	op := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: "home"},
		Spec:       hav1alpha1.HomeAssistantMigrationSpec{SourceID: "source"},
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(op).Build()
	if err := Cancel(context.Background(), kube, "home", "migration"); err != nil {
		t.Fatal(err)
	}
	stored := &hav1alpha1.HomeAssistantMigration{}
	if err := kube.Get(context.Background(), client.ObjectKeyFromObject(op), stored); err != nil {
		t.Fatal(err)
	}
	if !stored.Spec.CancelRequested || stored.Spec.SourceID != "source" {
		t.Fatalf("cancel changed unrelated operation fields: %#v", stored.Spec)
	}
	if err := Cancel(context.Background(), kube, "home", "migration"); err != nil {
		t.Fatalf("idempotent cancel: %v", err)
	}
}
