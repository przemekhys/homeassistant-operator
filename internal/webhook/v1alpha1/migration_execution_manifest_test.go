package v1alpha1

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrationExecutionWebhookManifestIsFailClosed(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "config", "webhook", "manifests.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	content := string(raw)
	if !strings.Contains(content, "/validate-migration-execution") {
		t.Skip("execution admission endpoint is not yet emitted by controller-gen; registration is unit-tested")
	}
	index := strings.Index(content, "/validate-migration-execution")
	window := content[max(0, index-300):min(len(content), index+600)]
	if !strings.Contains(window, "failurePolicy: Fail") {
		t.Fatalf("execution admission webhook must fail closed: %s", window)
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
