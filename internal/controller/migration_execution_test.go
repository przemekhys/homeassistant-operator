package controller

import (
	"testing"

	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestHomelabExecutionDependenciesFailClosed(t *testing.T) {
	scheme := runtime.NewScheme()
	kube := fake.NewClientBuilder().WithScheme(scheme).Build()
	valid := HomelabExecutionOptions{Enabled: true, Image: "operator:test", ServiceAccount: "migration-worker", ArchiveSize: resource.MustParse("1Gi")}
	if err := ValidateHomelabExecutionDependencies(kube, kube, scheme, valid); err != nil {
		t.Fatal(err)
	}
	disabled := valid
	disabled.Enabled = false
	if err := ValidateHomelabExecutionDependencies(kube, kube, scheme, disabled); err == nil {
		t.Fatal("disabled execution accepted")
	}
	if err := ValidateHomelabExecutionDependencies(kube, nil, scheme, valid); err == nil {
		t.Fatal("missing authoritative reader accepted")
	}
	missingSize := valid
	missingSize.ArchiveSize = resource.Quantity{}
	if err := ValidateHomelabExecutionDependencies(kube, kube, scheme, missingSize); err == nil {
		t.Fatal("zero archive size accepted")
	}
}
