package e2e

import "os"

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
