package e2e

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/przemekhys/homeassistant-operator/internal/migration"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

// These are local policy checks, not a claim that any real HA image has been
// exercised. The opt-in cluster tests use MIGRATION_HA_VERSION or HA_VERSION
// for each of the same three releases and validate evidence from that image.
func TestMigrationVersionScenarioMatrix(t *testing.T) {
	for _, scenario := range []struct {
		version string
		legacy  bool
	}{
		{"2026.11.0", true},
		{"2026.12.2", true},
		{"2026.10.4", false},
	} {
		t.Run(scenario.version, func(t *testing.T) {
			if err := migration.CheckVersionDirection(scenario.version, scenario.version); err != nil {
				t.Fatalf("stable version is not comparable: %v", err)
			}
			legacy, ok := migration.ArchiveProfileForVersion(scenario.version)
			if ok != scenario.legacy {
				t.Fatal("legacy profile classification changed")
			}
			assertObservedArchiveProfile(t, scenario.version, &migration.ArchiveValidation{
				Profile: "ha-metadata-v2-securetar-v3-gzip-tar-v1",
			})
			if ok {
				assertObservedArchiveProfile(t, scenario.version, &migration.ArchiveValidation{Profile: legacy})
			}
		})
	}
	if err := migration.CheckVersionDirection("2026.12.2", "2026.11.0"); err == nil {
		t.Fatal("older target must not be authorised")
	}
}

func TestSubstitutedArchiveReaderDoesNotModifyStoredEvidence(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(migration.ArchiveDescriptor{Digest: "original"})
	if err != nil {
		t.Fatal(err)
	}
	original := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "descriptor", Namespace: "default",
		OwnerReferences: []metav1.OwnerReference{{Name: "migration", UID: "original-uid"}}},
		Data: map[string]string{"descriptor.json": string(data)}}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(original).Build()
	for _, mode := range []string{"descriptor-owner", "descriptor-digest"} {
		t.Run(mode, func(t *testing.T) {
			changed := &corev1.ConfigMap{}
			if err := (substitutedArchiveReader{Reader: kube, mode: mode}).Get(context.Background(), client.ObjectKeyFromObject(original), changed); err != nil {
				t.Fatal(err)
			}
			if mode == "descriptor-owner" && len(changed.OwnerReferences) != 0 {
				t.Fatal("reader did not substitute owner")
			}
			if mode == "descriptor-digest" && changed.Data["descriptor.json"] == original.Data["descriptor.json"] {
				t.Fatal("reader did not substitute digest")
			}
			stored := &corev1.ConfigMap{}
			if err := kube.Get(context.Background(), client.ObjectKeyFromObject(original), stored); err != nil ||
				len(stored.OwnerReferences) != 1 || stored.Data["descriptor.json"] != original.Data["descriptor.json"] {
				t.Fatal("substitution changed the actual evidence")
			}
		})
	}
}
