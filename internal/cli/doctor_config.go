package cli

import (
	"fmt"
	"path"
	"regexp"
	"strings"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
)

func checkVersions(home *hav1.HomeAssistant) CategoryResult {
	freshness := FreshnessFor(home.Generation, home.Status.ObservedGeneration)
	if freshness != FreshnessCurrent {
		return newCategory(CategoryVersions, []CheckResult{
			checkUnknown(
				fmt.Sprintf("HomeAssistant status generation is %s (generation %d, observed %d)", freshness, home.Generation, home.Status.ObservedGeneration),
				"Wait for the operator to observe the current generation, then re-run doctor before comparing versions",
			),
		})
	}
	if strings.TrimSpace(home.Status.Version) == "" {
		return newCategory(CategoryVersions, []CheckResult{
			checkUnknown("HomeAssistant status does not report an observed version", "Wait for reconciliation and inspect HomeAssistant status.version"),
		})
	}
	desired := home.Spec.Version
	if desired == "" {
		desired = "stable"
	}
	if desired != home.Status.Version {
		return newCategory(CategoryVersions, []CheckResult{
			checkProblem(
				fmt.Sprintf("desired Home Assistant version %q does not match observed status version %q", desired, home.Status.Version),
				"Check the Home Assistant pod image and reconciliation events; wait for an in-progress rollout or correct spec.version before retrying",
				fmt.Sprintf("spec.version=%q interpreted as %q, status.version=%q", home.Spec.Version, desired, home.Status.Version),
			),
		})
	}
	return newCategory(CategoryVersions, []CheckResult{
		checkOK(
			fmt.Sprintf("observed Home Assistant version %q matches the desired version", home.Status.Version),
			fmt.Sprintf("spec.version=%q, status.version=%q", home.Spec.Version, home.Status.Version),
		),
	})
}

var deviceVolumeNamePattern = regexp.MustCompile(`^device-[0-9]+$`)

var reservedVolumeNames = map[string]struct{}{
	"config":                 {},
	"ha-configuration":       {},
	"ha-recorder-db":         {},
	"ha-secrets":             {},
	"community-repositories": {},
}

var reservedMountPaths = map[string]struct{}{
	"/config":                      {},
	"/config/configuration.yaml":   {},
	"/config/configuration.d":      {},
	"/config/recorder_db_url.yaml": {},
	"/config/secrets.yaml":         {},
}

func reservedMountPath(cleaned string) bool {
	if _, reserved := reservedMountPaths[cleaned]; reserved {
		return true
	}
	return strings.HasPrefix(cleaned, "/config/configuration.d/")
}

func checkMounts(home *hav1.HomeAssistant) CategoryResult {
	if home.Spec.AdditionalVolumes == nil {
		return newCategory(CategoryMounts, []CheckResult{checkOK("no additional volume mounts conflict with operator-managed mounts")})
	}
	var checks []CheckResult
	additional := home.Spec.AdditionalVolumes
	declaredVolumes := map[string]int{}
	for i, volume := range additional.Volumes {
		field := fmt.Sprintf("spec.additionalVolumes.volumes[%d]", i)
		if _, reserved := reservedVolumeNames[volume.Name]; reserved || deviceVolumeNamePattern.MatchString(volume.Name) {
			checks = append(checks, checkProblem(
				fmt.Sprintf("additional volume name %q is reserved by the operator", volume.Name),
				fmt.Sprintf("Rename %s.name and update the matching mount reference; do not reuse operator-owned volume names", field),
				fmt.Sprintf("%s.name=%q", field, volume.Name),
			))
		}
		if previous, duplicate := declaredVolumes[volume.Name]; duplicate {
			checks = append(checks, checkProblem(
				fmt.Sprintf("additional volume name %q is declared more than once", volume.Name),
				fmt.Sprintf("Remove or rename the duplicate volume declaration at %s; volumes[%d] already uses this name", field, previous),
				fmt.Sprintf("%s.name duplicates spec.additionalVolumes.volumes[%d].name", field, previous),
			))
		} else {
			declaredVolumes[volume.Name] = i
		}
	}
	seenMountPaths := map[string]int{}
	for i, mount := range additional.VolumeMounts {
		field := fmt.Sprintf("spec.additionalVolumes.volumeMounts[%d]", i)
		cleaned := mount.MountPath
		if cleaned == "" {
			checks = append(checks, checkProblem(
				fmt.Sprintf("additional volume mount %s has an empty mount path", field),
				"Set a non-empty mountPath that does not overlap operator-managed paths",
				fmt.Sprintf("%s.name=%q", field, mount.Name),
			))
			continue
		}
		cleaned = path.Clean(cleaned)
		if _, reserved := reservedVolumeNames[mount.Name]; reserved || deviceVolumeNamePattern.MatchString(mount.Name) {
			checks = append(checks, checkProblem(
				fmt.Sprintf("additional volume mount name %q is reserved by the operator", mount.Name),
				fmt.Sprintf("Change %s.name to reference a user-declared additional volume", field),
				fmt.Sprintf("%s.name=%q", field, mount.Name),
			))
		} else if _, exists := declaredVolumes[mount.Name]; !exists {
			checks = append(checks, checkProblem(
				fmt.Sprintf("additional volume mount %q references an undeclared volume", mount.Name),
				fmt.Sprintf("Declare volume %q in spec.additionalVolumes.volumes or correct %s.name", mount.Name, field),
				fmt.Sprintf("%s.name=%q", field, mount.Name),
			))
		}
		if reservedMountPath(cleaned) {
			checks = append(checks, checkProblem(
				fmt.Sprintf("additional mount path %q is reserved by the operator", cleaned),
				fmt.Sprintf("Move %s.mountPath outside /config and the operator-managed configuration paths", field),
				fmt.Sprintf("%s.mountPath=%q", field, mount.MountPath),
			))
		}
		if previous, duplicate := seenMountPaths[cleaned]; duplicate {
			checks = append(checks, checkProblem(
				fmt.Sprintf("additional mount path %q is used more than once", cleaned),
				fmt.Sprintf("Remove or change the duplicate mount path at %s; volumeMounts[%d] already uses it", field, previous),
				fmt.Sprintf("%s.mountPath duplicates spec.additionalVolumes.volumeMounts[%d].mountPath", field, previous),
			))
		} else {
			seenMountPaths[cleaned] = i
		}
		if home.Spec.Alpha != nil {
			for deviceIndex, device := range home.Spec.Alpha.Devices {
				devicePath := device.ContainerPath
				if devicePath == "" {
					devicePath = device.HostPath
				}
				if cleaned == path.Clean(devicePath) {
					checks = append(checks, checkProblem(
						fmt.Sprintf("additional mount path %q conflicts with device mount spec.alpha.devices[%d]", cleaned, deviceIndex),
						fmt.Sprintf("Change %s.mountPath or the device containerPath so they do not overlap", field),
						fmt.Sprintf("%s.mountPath=%q", field, cleaned),
					))
				}
			}
		}
	}
	if len(checks) == 0 {
		checks = append(checks, checkOK("no additional volume or mount conflicts were found"))
	}
	return newCategory(CategoryMounts, checks)
}
