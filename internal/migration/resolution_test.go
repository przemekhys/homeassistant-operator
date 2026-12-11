package migration

import (
	"context"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
)

func TestAbortAppendsEvidenceFreeResolutionIdempotently(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	op := &hav1alpha1.HomeAssistantMigration{ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: "home"}}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(op).Build()
	id := "sha256:" + strings.Repeat("a", 64)
	if err := Abort(context.Background(), kube, "home", "migration", "backup", id); err != nil {
		t.Fatal(err)
	}
	if err := Abort(context.Background(), kube, "home", "migration", "backup", id); err != nil {
		t.Fatal(err)
	}
	stored := &hav1alpha1.HomeAssistantMigration{}
	if err := kube.Get(context.Background(), client.ObjectKeyFromObject(op), stored); err != nil {
		t.Fatal(err)
	}
	if len(stored.Spec.Resolutions) != 1 || stored.Spec.Resolutions[0].EvidenceRef != nil {
		t.Fatalf("abort resolution = %#v", stored.Spec.Resolutions)
	}
}
