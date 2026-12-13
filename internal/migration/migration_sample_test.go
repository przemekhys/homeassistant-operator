package migration

import (
	"os"
	"testing"

	"k8s.io/apimachinery/pkg/util/yaml"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
)

func TestMigrationTargetSampleIncludesRequiredConfiguration(t *testing.T) {
	f, err := os.Open("../../config/samples/migration/target.yaml")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	decoder := yaml.NewYAMLOrJSONDecoder(f, 4096)
	var target hav1.HomeAssistant
	if err := decoder.Decode(&target); err != nil {
		t.Fatal(err)
	}
	var configuration hav1.HomeAssistantConfiguration
	if err := decoder.Decode(&configuration); err != nil {
		t.Fatalf("target sample lacks HomeAssistantConfiguration: %v", err)
	}
	if target.Name == "" || configuration.Name != target.Name+"-config" ||
		configuration.Spec.HomeAssistantRef.Name != target.Name {
		t.Fatalf("sample configuration does not reference the target: %#v %#v", target.Name, configuration.Spec.HomeAssistantRef)
	}
}
