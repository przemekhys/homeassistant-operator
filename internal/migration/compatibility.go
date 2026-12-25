package migration

import (
	"fmt"
	"sort"
	"strings"
)

// Archive profiles are qualified as a pair: the Home Assistant Core version and
// the backup archive format observed for that version. Adding a version here is
// the single explicit policy change required to support it. Every stage
// (preflight, worker, archive validation, source evidence and restore proof)
// resolves the same table, so the operator cannot accept a target version that
// the worker cannot validate.
type archiveProfile struct {
	Version string
	Profile string
}

var qualifiedArchiveProfiles = []archiveProfile{
	{Version: "2026.11.0", Profile: "ha-container-2026.11.0-securetar-v3"},
	// Adding another version requires an exact entry after a real backup/restore
	// qualification. See docs/reference/compatibility.md.
}

// ArchiveValidationProfile is retained for archive descriptors written before
// the policy table existed. New descriptors use ArchiveProfileForVersion.
const ArchiveValidationProfile = "ha-container-2026.11.0-securetar-v3"

// SupportedHomeAssistantVersions returns the qualified versions in stable order.
func SupportedHomeAssistantVersions() []string {
	versions := make([]string, 0, len(qualifiedArchiveProfiles))
	for _, profile := range qualifiedArchiveProfiles {
		versions = append(versions, profile.Version)
	}
	sort.Strings(versions)
	return versions
}

// SupportedHomeAssistantVersionsText is used in safe status remediation text.
func SupportedHomeAssistantVersionsText() string {
	return strings.Join(SupportedHomeAssistantVersions(), ", ")
}

// SupportedHomeAssistantVersion reports whether an exact Core version has a
// qualified archive profile. Unknown, empty and malformed values fail closed;
// a semver range is deliberately not accepted as proof of compatibility.
func SupportedHomeAssistantVersion(version string) bool {
	_, ok := ArchiveProfileForVersion(version)
	return ok
}

// ArchiveProfileForVersion resolves the archive profile for an exact version.
func ArchiveProfileForVersion(version string) (string, bool) {
	version = strings.TrimSpace(version)
	for _, profile := range qualifiedArchiveProfiles {
		if profile.Version == version {
			return profile.Profile, true
		}
	}
	return "", false
}

// SupportedArchiveProfile reports whether a persisted descriptor was produced
// by one of the qualified profiles. Old descriptors keep their exact profile
// string and remain valid.
func SupportedArchiveProfile(profile string) bool {
	profile = strings.TrimSpace(profile)
	if profile == "" {
		return false
	}
	for _, qualified := range qualifiedArchiveProfiles {
		if qualified.Profile == profile {
			return true
		}
	}
	return false
}

// UnsupportedVersionRemediation explains how to resolve a rejected version
// without suggesting an unverified override.
func UnsupportedVersionRemediation(detected string) string {
	detected = strings.TrimSpace(detected)
	if detected == "" {
		detected = "unknown"
	}
	return fmt.Sprintf(
		"detected Home Assistant version %s; this operator qualifies %s. Run both source and target on a qualified version or upgrade the operator image.",
		detected, SupportedHomeAssistantVersionsText(),
	)
}

// UnsupportedVersionError is returned by workers that cannot validate a live
// source profile. It names the supported versions without including secrets.
func UnsupportedVersionError(detected string) error {
	return fmt.Errorf("%w: %s", errUnsupportedArchiveProfile, UnsupportedVersionRemediation(detected))
}
