package e2e

import (
	"os"
	"testing"

	"github.com/przemekhys/homeassistant-operator/internal/migration"
)

// migrationHAVersion selects the Home Assistant Container version used by the
// migration E2E scenarios. The default is the fully exercised version; set
// MIGRATION_HA_VERSION to qualify another version against the same test.
func migrationHAVersion() string {
	version := os.Getenv("MIGRATION_HA_VERSION")
	if version == "" {
		version = "2026.11.0"
	}
	return version
}

// migrationHAImage is the matching container image reference.
func migrationHAImage() string {
	return "ghcr.io/home-assistant/home-assistant:" + migrationHAVersion()
}

// assertObservedArchiveProfile accepts the new format-derived profile as well
// as a matching historical profile. A version number by itself is not proof of
// an archive format; ReadValidatedBackupEvidence checks the actual bindings.
func assertObservedArchiveProfile(t *testing.T, version string, validation *migration.ArchiveValidation) {
	t.Helper()
	if validation == nil || !migration.SupportedArchiveProfile(validation.Profile) {
		t.Fatal("archive validation profile is unavailable")
	}
	if legacy, ok := migration.ArchiveProfileForVersion(version); ok && validation.Profile == legacy {
		return
	}
	if validation.Profile != "ha-metadata-v2-securetar-v3-gzip-tar-v1" {
		t.Fatalf("profile %q is not bound to version %s or the detected format", validation.Profile, version)
	}
}
