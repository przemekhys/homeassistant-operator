package migration

import (
	"strings"
	"testing"
)

func TestCompatibilityPolicyIsExplicitAndFailsClosed(t *testing.T) {
	versions := SupportedHomeAssistantVersions()
	if len(versions) == 0 {
		t.Fatal("compatibility policy is empty")
	}
	if !SupportedHomeAssistantVersion("2026.11.0") {
		t.Fatal("2026.11.0 is not qualified")
	}
	profile, ok := ArchiveProfileForVersion("2026.11.0")
	if !ok || profile == "" || !SupportedArchiveProfile(profile) {
		t.Fatalf("2026.11.0 profile unresolved: %q %v", profile, ok)
	}
	for _, version := range []string{"", "2026.10.4", "2026.12.2", "2026.11", "latest", "2026.11.0-rc.1"} {
		if SupportedHomeAssistantVersion(version) {
			t.Fatalf("unqualified version accepted: %q", version)
		}
	}
	if SupportedArchiveProfile("") || SupportedArchiveProfile("unknown") {
		t.Fatal("unknown archive profile accepted")
	}
	remediation := UnsupportedVersionRemediation("2026.12.2")
	if !strings.Contains(remediation, "2026.12.2") || !strings.Contains(remediation, "2026.11.0") ||
		!strings.Contains(remediation, "qualified") {
		t.Fatalf("remediation is not actionable: %s", remediation)
	}
}
