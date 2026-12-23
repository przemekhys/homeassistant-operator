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
	for _, version := range []string{"2026.11.0", "2026.12.2"} {
		if !SupportedHomeAssistantVersion(version) {
			t.Fatalf("%s is not qualified", version)
		}
		profile, ok := ArchiveProfileForVersion(version)
		if !ok || profile == "" || !SupportedArchiveProfile(profile) {
			t.Fatalf("%s profile unresolved: %q %v", version, profile, ok)
		}
	}
	for _, version := range []string{"", "2026.10.4", "2026.11", "latest", "2026.11.0-rc.1"} {
		if SupportedHomeAssistantVersion(version) {
			t.Fatalf("unqualified version accepted: %q", version)
		}
	}
	if SupportedArchiveProfile("") || SupportedArchiveProfile("unknown") {
		t.Fatal("unknown archive profile accepted")
	}
	remediation := UnsupportedVersionRemediation("2026.10.4")
	if !strings.Contains(remediation, "2026.10.4") || !strings.Contains(remediation, "2026.11.0") ||
		!strings.Contains(remediation, "qualified") {
		t.Fatalf("remediation is not actionable: %s", remediation)
	}
}

func TestCompareStableHAVersions(t *testing.T) {
	tests := []struct {
		source, target string
		wantErr        bool
	}{
		{"2026.11.0", "2026.11.0", false},
		{"2026.12.2", "2027.1.0", false},
		{"2026.12.2", "2026.11.0", true},
		{"2026.12.2", "2026.12.2", false},
		{"2026.12.2", "2027.1.0-custom", true},
		{"2027.1.1", "2027.1.0", true},
		{"2027.10.0", "2027.2.0", true},
		{"", "2027.1.0", true},
		{"2026.11.0", "", true},
		{"latest", "2027.1.0", true},
		{"2026.11.0", "2027.1.0-rc.1", true},
		{"2026.11.0", "2027.1.custom", true},
		{"2026.11", "2027.1.0", true},
		{"2026.13.0", "2027.1.0", true},
		{"2026.0.0", "2027.1.0", true},
		{"2026.01.0", "2027.1.0", true},
	}
	for _, tt := range tests {
		t.Run(tt.source+"-to-"+tt.target, func(t *testing.T) {
			err := CheckVersionDirection(tt.source, tt.target)
			if (err != nil) != tt.wantErr {
				t.Fatalf("CheckVersionDirection(%q, %q) = %v; want error %v", tt.source, tt.target, err, tt.wantErr)
			}
		})
	}
}
