/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	"sigs.k8s.io/controller-runtime/pkg/client"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
)

const (
	communityRepositoriesVolumeName      = "community-repositories"
	communityRepositoriesMountPath       = "/etc/community-repositories"
	communityRepositoriesFileEnv         = "COMMUNITY_REPOSITORIES_FILE"
	communityRepositoriesFilePath        = communityRepositoriesMountPath + "/repositories.json"
	communityRepositoryPollIntervalS     = "30"
	communityRepositoryInitContainerName = "community-repository-init"
)

// hasCommunityRepositories reports whether at least one HomeAssistantCommunityRepository
// targets ha, which gates the sidecar/init-container/ConfigMap-volume injection.
// A List error is propagated rather than treated as
// "no": silently degrading to "no repositories" on a transient API error would let
// callers build a StatefulSet spec that strips an already-installed sidecar, doing
// an unwanted rolling restart the moment the API server hiccups.
func hasCommunityRepositories(ctx context.Context, c client.Client, ha *hav1.HomeAssistant) (bool, error) {
	list := &hav1.HomeAssistantCommunityRepositoryList{}
	if err := c.List(ctx, list, client.InNamespace(ha.Namespace)); err != nil {
		return false, err
	}
	for _, item := range list.Items {
		if item.Spec.HomeAssistantRef.Name == ha.Name {
			return true, nil
		}
	}
	return false, nil
}

// buildCommunityRepositoryConfigMapVolume returns the read-only volume exposing the
// aggregate ConfigMap to the init-container and sidecar. Optional=true so pod
// creation never blocks on a race with HomeAssistantCommunityRepositoryReconciler
// creating the ConfigMap (same pattern as operatorIPConfigMapKey).
func buildCommunityRepositoryConfigMapVolume(ha *hav1.HomeAssistant) corev1.Volume {
	optional := true
	return corev1.Volume{
		Name: communityRepositoriesVolumeName,
		VolumeSource: corev1.VolumeSource{
			ConfigMap: &corev1.ConfigMapVolumeSource{
				LocalObjectReference: corev1.LocalObjectReference{
					Name: communityRepositoriesConfigMapName(ha.Name),
				},
				Optional: &optional,
			},
		},
	}
}

func communityRepositoryVolumeMount() corev1.VolumeMount {
	return corev1.VolumeMount{
		Name:      communityRepositoriesVolumeName,
		MountPath: communityRepositoriesMountPath,
		ReadOnly:  true,
	}
}

func addCommunityRepositoryHashAnnotation(
	ctx context.Context,
	c client.Client,
	ha *hav1.HomeAssistant,
	annotations map[string]string,
) error {
	communityConfig := &corev1.ConfigMap{}
	key := client.ObjectKey{Name: communityRepositoriesConfigMapName(ha.Name), Namespace: ha.Namespace}
	if err := c.Get(ctx, key, communityConfig); err != nil {
		if k8serrors.IsNotFound(err) {
			return err
		}
		return fmt.Errorf("failed to get community repository ConfigMap: %w", err)
	}
	annotations[communityRepositoryHashAnnotationKey] =
		calculateIntegrationRepositoryHash(communityConfig.Data[communityRepositoriesConfigMapKey])
	return nil
}

func calculateIntegrationRepositoryHash(configMapContent string) string {
	var payload communityRepositoriesConfigMapPayload
	_ = json.Unmarshal([]byte(configMapContent), &payload)
	var fingerprint strings.Builder
	for _, entry := range payload.Repositories {
		if entry.Category == string(hav1.CategoryIntegration) {
			for _, field := range []string{
				entry.Category, entry.Repository, entry.Ref, entry.ResolvedTarget, entry.SourcePath,
			} {
				fingerprint.WriteString(field)
				fingerprint.WriteByte(0)
			}
		}
	}
	return calculateConfigHash(fingerprint.String())
}

// buildCommunityRepositoryInitContainer materializes "integration" category
// repositories into /config/custom_components/ before Home Assistant starts —
// the one category that requires a restart to load, so it must be in place before
// the main container's Python process starts importing components. Reuses the HA
// image (already cached on the node, already has Python) rather than pulling a new
// image, exactly like buildUnbanInitContainer.
func (r *HomeAssistantReconciler) buildCommunityRepositoryInitContainer(ha *hav1.HomeAssistant) corev1.Container {
	haImage := homeAssistantImageRef(ha)

	return corev1.Container{
		Name:            communityRepositoryInitContainerName,
		Image:           haImage,
		ImagePullPolicy: corev1.PullIfNotPresent,
		Command:         []string{"python3", "-u", "-c", communityRepositoryInitScript},
		Env: append(communityRepositoryBaseEnv(),
			corev1.EnvVar{Name: "HA_CONFIG_DIR", Value: "/config"},
			corev1.EnvVar{
				Name: "COMMUNITY_REPOSITORIES_HASH",
				ValueFrom: &corev1.EnvVarSource{FieldRef: &corev1.ObjectFieldSelector{
					FieldPath: fmt.Sprintf("metadata.annotations['%s']", communityRepositoryHashAnnotationKey),
				}},
			},
		),
		VolumeMounts: []corev1.VolumeMount{
			{Name: "config", MountPath: "/config"},
			communityRepositoryVolumeMount(),
		},
	}
}

// communityRepositoryBaseEnv returns the env vars shared by the init-container and
// sidecar. CODELOAD_BASE_URL is only set (overriding the Python scripts' own
// "https://codeload.github.com" default) when the operator itself was started with
// COMMUNITY_REPOSITORY_CODELOAD_BASE_URL set — used exclusively by E2E tests to
// redirect fetches to an in-cluster fixture server; production deployments never
// set this and get the real GitHub host.
func communityRepositoryBaseEnv() []corev1.EnvVar {
	env := []corev1.EnvVar{
		{Name: communityRepositoriesFileEnv, Value: communityRepositoriesFilePath},
	}
	if base := os.Getenv("COMMUNITY_REPOSITORY_CODELOAD_BASE_URL"); base != "" {
		env = append(env, corev1.EnvVar{Name: "CODELOAD_BASE_URL", Value: base})
	}
	if base := os.Getenv("COMMUNITY_REPOSITORY_GITHUB_API_BASE_URL"); base != "" {
		env = append(env, corev1.EnvVar{Name: "GITHUB_API_BASE_URL", Value: base})
	}
	return env
}

// buildCommunityRepositorySidecar runs alongside the main HA container for the
// pod's whole lifetime, polling the aggregate ConfigMap every ~30s and
// materializing/removing files for the four categories that don't require a
// restart (theme, python_script, template, plugin). It never calls the Kubernetes
// API and never calls the Home Assistant API — activation (reload/Lovelace
// registration) is exclusively the operator's job, once it confirms the file
// landed. Reuses the HA image, same rationale as the init container above.
func (r *HomeAssistantReconciler) buildCommunityRepositorySidecar(ha *hav1.HomeAssistant) corev1.Container {
	haImage := homeAssistantImageRef(ha)

	return corev1.Container{
		Name:            "community-repository-sidecar",
		Image:           haImage,
		ImagePullPolicy: corev1.PullIfNotPresent,
		Command:         []string{"python3", "-u", "-c", communityRepositorySidecarScript},
		Env: append(communityRepositoryBaseEnv(),
			corev1.EnvVar{Name: "HA_CONFIG_DIR", Value: "/config"},
			corev1.EnvVar{Name: "COMMUNITY_REPOSITORIES_POLL_INTERVAL", Value: communityRepositoryPollIntervalS},
		),
		VolumeMounts: []corev1.VolumeMount{
			{Name: "config", MountPath: "/config"},
			communityRepositoryVolumeMount(),
		},
		// Lightweight by design: the target platform is k3s on ARM64 single-board
		// machines, where every reserved megabyte competes with Home Assistant
		// itself. This is a small polling file-sync loop, not a service.
		Resources: corev1.ResourceRequirements{
			Requests: corev1.ResourceList{
				corev1.ResourceCPU:    resource.MustParse("10m"),
				corev1.ResourceMemory: resource.MustParse("32Mi"),
			},
			Limits: corev1.ResourceList{
				corev1.ResourceCPU:    resource.MustParse("100m"),
				corev1.ResourceMemory: resource.MustParse("64Mi"),
			},
		},
	}
}

// homeAssistantImageRef returns the same image:version HA itself runs, so the
// init-container/sidecar are always guaranteed to have Python and are already
// cached on the node (no extra image pull).
func homeAssistantImageRef(ha *hav1.HomeAssistant) string {
	image := defaultImage
	if ha.Spec.Image != "" {
		image = ha.Spec.Image
	}
	version := defaultVersion
	if ha.Spec.Version != "" {
		version = ha.Spec.Version
	}
	return fmt.Sprintf("%s:%s", image, version)
}

// communityRepositoryInitScript materializes "integration"-category entries only
// (see buildCommunityRepositoryInitContainer doc comment). Stdlib-only (no pip
// deps): json, os, shutil, sys, tarfile, tempfile, urllib.request.
const communityRepositoryInitScript = `
import hashlib, json, os, shutil, sys, tarfile, tempfile, urllib.request

REPO_FILE = os.environ.get('COMMUNITY_REPOSITORIES_FILE', '/etc/community-repositories/repositories.json')
CONFIG_DIR = os.environ.get('HA_CONFIG_DIR', '/config')
CODELOAD_BASE = os.environ.get('CODELOAD_BASE_URL', 'https://codeload.github.com')
EXPECTED_HASH = os.environ.get('COMMUNITY_REPOSITORIES_HASH', '')
TERMINATION_LOG = '/dev/termination-log'
STATE_FILE = os.path.join(CONFIG_DIR, '.community_repositories_integration_state.json')

# HACS repos are tiny plain-text source trees; these bound worst-case disk use
# against a malicious or misbehaving upstream repository/host.
MAX_DOWNLOAD_BYTES = 100 * 1024 * 1024
MAX_EXTRACTED_BYTES = 100 * 1024 * 1024


def load_entries():
    if not EXPECTED_HASH:
        raise RuntimeError('pod is missing the expected repository configuration hash')
    with open(REPO_FILE, 'rb') as f:
        raw = f.read()
    data = json.loads(raw)
    entries = [e for e in data.get('repositories', []) if e.get('category') == 'integration']
    fingerprint = ''.join('\0'.join((
        e['category'], e['repository'], e['ref'], e['resolvedTarget'], e['sourcePath'])) + '\0'
        for e in entries).encode()
    actual_hash = hashlib.sha256(fingerprint).hexdigest()
    if actual_hash != EXPECTED_HASH:
        raise RuntimeError('repository configuration hash mismatch: expected {}, got {}'.format(
            EXPECTED_HASH, actual_hash))
    return entries


def load_owned_targets():
    if not os.path.exists(STATE_FILE):
        return set()
    with open(STATE_FILE) as f:
        data = json.load(f)
    targets = data.get('ownedTargets')
    if not isinstance(targets, list) or not all(isinstance(target, str) for target in targets):
        raise RuntimeError('invalid integration ownership state')
    return set(targets)


def save_owned_targets(targets):
    staged = STATE_FILE + '.tmp'
    with open(staged, 'w') as f:
        json.dump({'ownedTargets': sorted(targets)}, f)
    os.replace(staged, STATE_FILE)


def integration_paths(target):
    if not target or os.path.basename(target) != target or target in ('.', '..'):
        raise RuntimeError('unsafe integration target: ' + target)
    parent = os.path.join(CONFIG_DIR, 'custom_components')
    return (os.path.join(parent, target), os.path.join(parent, '.community-repository-backup-' + target))


def remove_path(path):
    if os.path.isdir(path) and not os.path.islink(path):
        shutil.rmtree(path)
    elif os.path.lexists(path):
        os.remove(path)


def recover_backup(dest, backup):
    if not os.path.lexists(backup):
        return
    if os.path.lexists(dest):
        remove_path(backup)
    else:
        os.replace(backup, dest)


def copy_limited(src, dst, limit):
    copied = 0
    while True:
        chunk = src.read(65536)
        if not chunk:
            return
        copied += len(chunk)
        if copied > limit:
            raise RuntimeError('download exceeds {} byte limit'.format(limit))
        dst.write(chunk)


def safe_extractall(tar, path):
    abs_path = os.path.abspath(path)
    total = 0
    for member in tar.getmembers():
        member_path = os.path.abspath(os.path.join(path, member.name))
        if not (member_path == abs_path or member_path.startswith(abs_path + os.sep)):
            raise RuntimeError('unsafe path in tarball: ' + member.name)
        if member.isfile():
            total += member.size
            if total > MAX_EXTRACTED_BYTES:
                raise RuntimeError('extracted content exceeds {} byte limit'.format(MAX_EXTRACTED_BYTES))
    try:
        tar.extractall(path, filter='data')
    except TypeError:
        tar.extractall(path)


def fetch_and_place(entry):
    dest, backup = integration_paths(entry['resolvedTarget'])
    os.makedirs(os.path.dirname(dest), exist_ok=True)
    recover_backup(dest, backup)
    url = "{}/{}/tar.gz/{}".format(CODELOAD_BASE, entry['repository'], entry['ref'])
    with urllib.request.urlopen(url, timeout=30) as resp:
        with tempfile.TemporaryDirectory() as tmp:
            tar_path = os.path.join(tmp, 'repo.tar.gz')
            with open(tar_path, 'wb') as f:
                copy_limited(resp, f, MAX_DOWNLOAD_BYTES)
            extract_dir = os.path.join(tmp, 'extracted')
            os.makedirs(extract_dir, exist_ok=True)
            with tarfile.open(tar_path, 'r:gz') as tar:
                safe_extractall(tar, extract_dir)
            top_level = os.listdir(extract_dir)
            if len(top_level) != 1:
                raise RuntimeError('expected a single top-level directory, found {}'.format(len(top_level)))
            root = os.path.join(extract_dir, top_level[0])
            src = os.path.join(root, entry['sourcePath'])
            staged = tempfile.mkdtemp(prefix='.community-repository-', dir=os.path.dirname(dest))
            shutil.rmtree(staged)
            try:
                shutil.copytree(src, staged)
                if not os.path.isfile(os.path.join(staged, 'manifest.json')):
                    raise RuntimeError('materialized integration is missing manifest.json')
                had_dest = os.path.lexists(dest)
                if had_dest:
                    os.replace(dest, backup)
                try:
                    os.replace(staged, dest)
                except Exception:
                    remove_path(dest)
                    if had_dest and os.path.lexists(backup):
                        os.replace(backup, dest)
                    raise
                remove_path(backup)
            finally:
                remove_path(staged)


def remove_owned_target(target):
    dest, backup = integration_paths(target)
    recover_backup(dest, backup)
    remove_path(dest)
    remove_path(backup)


def main():
    errors = []
    try:
        entries = load_entries()
        owned_targets = load_owned_targets()
    except Exception as e:
        entries = []
        owned_targets = set()
        errors.append(str(e))
    else:
        current_targets = {entry['resolvedTarget'] for entry in entries}
        for entry in entries:
            try:
                fetch_and_place(entry)
                owned_targets.add(entry['resolvedTarget'])
                print('materialized integration {} from {}@{}'.format(
                    entry['resolvedTarget'], entry['repository'], entry['ref']))
            except Exception as e:
                errors.append('failed to materialize integration {}: {}'.format(entry.get('resolvedTarget'), e))
        if not errors:
            for target in owned_targets - current_targets:
                try:
                    remove_owned_target(target)
                    owned_targets.remove(target)
                    print('removed integration {}'.format(target))
                except Exception as e:
                    errors.append('failed to remove integration {}: {}'.format(target, e))
        try:
            save_owned_targets(owned_targets)
        except Exception as e:
            errors.append('failed to save integration ownership state: {}'.format(e))
    if errors:
        message = '; '.join(errors)
        print('ERROR: ' + message, file=sys.stderr)
        with open(TERMINATION_LOG, 'w') as f:
            f.write(message)
        raise SystemExit(1)
    with open(TERMINATION_LOG, 'w') as f:
        f.write(EXPECTED_HASH)


if __name__ == '__main__':
    main()
`

// communityRepositorySidecarScript polls the aggregate ConfigMap every
// COMMUNITY_REPOSITORIES_POLL_INTERVAL seconds and materializes/removes files for
// the four non-restart categories. State (which ref is currently installed at
// which path) is tracked in a small JSON file on the shared /config PVC so it
// survives sidecar container restarts without needing any Kubernetes API access.
const communityRepositorySidecarScript = `
import json, os, shutil, sys, tarfile, tempfile, time, urllib.parse, urllib.request

REPO_FILE = os.environ.get('COMMUNITY_REPOSITORIES_FILE', '/etc/community-repositories/repositories.json')
CONFIG_DIR = os.environ.get('HA_CONFIG_DIR', '/config')
CODELOAD_BASE = os.environ.get('CODELOAD_BASE_URL', 'https://codeload.github.com')
GITHUB_API_BASE = os.environ.get('GITHUB_API_BASE_URL', 'https://api.github.com')
STATE_FILE = os.path.join(CONFIG_DIR, '.community_repositories_sidecar_state.json')
POLL_INTERVAL_SECONDS = int(os.environ.get('COMMUNITY_REPOSITORIES_POLL_INTERVAL', '30'))

CATEGORY_DIRS = {
    'theme': 'themes',
    'python_script': 'python_scripts',
    'template': 'custom_templates',
    'plugin': 'www/community',
}

# HACS repos are tiny plain-text source trees; these bound worst-case disk use
# against a malicious or misbehaving upstream repository/host.
MAX_DOWNLOAD_BYTES = 100 * 1024 * 1024
MAX_EXTRACTED_BYTES = 100 * 1024 * 1024


def load_entries():
    if not os.path.exists(REPO_FILE):
        return []
    try:
        with open(REPO_FILE) as f:
            data = json.load(f)
    except (OSError, ValueError):
        return []
    return [e for e in data.get('repositories', []) if e.get('category') in CATEGORY_DIRS]


def load_state():
    if not os.path.exists(STATE_FILE):
        return {}
    try:
        with open(STATE_FILE) as f:
            return json.load(f)
    except (OSError, ValueError):
        return {}


def save_state(state):
    tmp_path = STATE_FILE + '.tmp'
    with open(tmp_path, 'w') as f:
        json.dump(state, f)
    os.replace(tmp_path, STATE_FILE)


def entry_key(entry):
    return "{}|{}".format(entry['category'], entry['resolvedTarget'])


def dest_path(entry):
    category_dir = CATEGORY_DIRS[entry['category']]
    basename = os.path.basename(entry['sourcePath'])
    return os.path.join(CONFIG_DIR, category_dir, basename)


def copy_limited(src, dst, limit):
    copied = 0
    while True:
        chunk = src.read(65536)
        if not chunk:
            return
        copied += len(chunk)
        if copied > limit:
            raise RuntimeError('download exceeds {} byte limit'.format(limit))
        dst.write(chunk)


def safe_extractall(tar, path):
    abs_path = os.path.abspath(path)
    total = 0
    for member in tar.getmembers():
        member_path = os.path.abspath(os.path.join(path, member.name))
        if not (member_path == abs_path or member_path.startswith(abs_path + os.sep)):
            raise RuntimeError('unsafe path in tarball: ' + member.name)
        if member.isfile():
            total += member.size
            if total > MAX_EXTRACTED_BYTES:
                raise RuntimeError('extracted content exceeds {} byte limit'.format(MAX_EXTRACTED_BYTES))
    try:
        tar.extractall(path, filter='data')
    except TypeError:
        tar.extractall(path)


def validate_release_url(url):
    parsed = urllib.parse.urlsplit(url)
    fixture = urllib.parse.urlsplit(GITHUB_API_BASE)
    if parsed.username or parsed.password:
        raise RuntimeError('credentials are not allowed in release download URLs')
    if GITHUB_API_BASE != 'https://api.github.com':
        if parsed.scheme in ('http', 'https') and (parsed.scheme, parsed.netloc) == (fixture.scheme, fixture.netloc):
            return
    if parsed.scheme != 'https' or parsed.port not in (None, 443) or parsed.hostname not in (
        'api.github.com', 'release-assets.githubusercontent.com', 'objects.githubusercontent.com',
    ):
        raise RuntimeError('unexpected release download URL')


class ReleaseRedirectHandler(urllib.request.HTTPRedirectHandler):
    max_redirections = 5

    def redirect_request(self, req, fp, code, msg, headers, newurl):
        validate_release_url(newurl)
        return super().redirect_request(req, fp, code, msg, headers, newurl)


def download_release(entry, staged):
    asset_id = entry.get('releaseAssetID')
    size = entry.get('releaseAssetSize')
    if type(asset_id) is not int or asset_id <= 0:
        raise RuntimeError('invalid release asset identity')
    if type(size) is not int or size <= 0 or size > MAX_DOWNLOAD_BYTES:
        raise RuntimeError('release asset exceeds download size limits')
    parts = entry['repository'].split('/')
    if len(parts) != 2 or any(not part or part in ('.', '..') for part in parts):
        raise RuntimeError('invalid release repository')
    repository = '/'.join(urllib.parse.quote(part, safe='') for part in parts)
    url = '{}/repos/{}/releases/assets/{}'.format(GITHUB_API_BASE, repository, asset_id)
    validate_release_url(url)
    request = urllib.request.Request(url, headers={'Accept': 'application/octet-stream'})
    opener = urllib.request.build_opener(ReleaseRedirectHandler())
    with opener.open(request, timeout=30) as resp:
        length = resp.headers.get('Content-Length')
        if length is not None and int(length) != size:
            raise RuntimeError('release asset size does not match metadata')
        copy_limited(resp, staged, MAX_DOWNLOAD_BYTES)
        if staged.tell() != size:
            raise RuntimeError('release asset size does not match metadata')


def fetch_release_and_place(entry):
    filename = entry['sourcePath']
    if (entry['category'] != 'plugin' or not filename or '/' in filename or '\\' in filename
            or not filename.endswith('.js')):
        raise RuntimeError('invalid plugin release asset filename')
    dest = dest_path(entry)
    os.makedirs(os.path.dirname(dest), exist_ok=True)
    staged = None
    try:
        with tempfile.NamedTemporaryFile(dir=os.path.dirname(dest), prefix='.community-', delete=False) as f:
            staged = f.name
            download_release(entry, f)
        os.chmod(staged, 0o644)
        os.replace(staged, dest)
        staged = None
    finally:
        if staged is not None:
            os.unlink(staged)


def fetch_and_place(entry):
    source_type = entry.get('sourceType', '')
    if source_type == 'release':
        fetch_release_and_place(entry)
        return
    if source_type not in ('', 'archive'):
        raise RuntimeError('unsupported repository source type')
    url = "{}/{}/tar.gz/{}".format(CODELOAD_BASE, entry['repository'], entry['ref'])
    with urllib.request.urlopen(url, timeout=30) as resp:
        with tempfile.TemporaryDirectory() as tmp:
            tar_path = os.path.join(tmp, 'repo.tar.gz')
            with open(tar_path, 'wb') as f:
                copy_limited(resp, f, MAX_DOWNLOAD_BYTES)
            extract_dir = os.path.join(tmp, 'extracted')
            os.makedirs(extract_dir, exist_ok=True)
            with tarfile.open(tar_path, 'r:gz') as tar:
                safe_extractall(tar, extract_dir)
            top_level = os.listdir(extract_dir)
            if len(top_level) != 1:
                raise RuntimeError('expected a single top-level directory, found {}'.format(len(top_level)))
            root = os.path.join(extract_dir, top_level[0])
            src = os.path.join(root, entry['sourcePath'])
            dest = dest_path(entry)
            os.makedirs(os.path.dirname(dest), exist_ok=True)
            if os.path.isdir(dest):
                shutil.rmtree(dest)
            elif os.path.exists(dest):
                os.remove(dest)
            if os.path.isdir(src):
                shutil.copytree(src, dest)
            else:
                shutil.copy2(src, dest)


def remove_installed(entry_state):
    dest = entry_state.get('dest')
    if not dest:
        return
    try:
        if os.path.isdir(dest):
            shutil.rmtree(dest)
        elif os.path.exists(dest):
            os.remove(dest)
    except OSError as e:
        print('WARNING: failed to remove {}: {}'.format(dest, e), file=sys.stderr)


def sync_once(state):
    entries = load_entries()
    wanted = {entry_key(e): e for e in entries}

    changed = False
    install_failed = False

    for key, entry in wanted.items():
        current = state.get(key)
        source = {key: entry.get(key) for key in (
            'repository', 'ref', 'sourcePath', 'sourceType', 'releaseAssetID', 'releaseAssetSize',
        )}
        if current is not None and current.get('ref') == entry['ref']:
            if current.get('source') == source:
                continue
            if current.get('source') is None and not entry.get('sourceType'):
                continue
        try:
            fetch_and_place(entry)
        except Exception as e:
            print('WARNING: failed to materialize {}: {}'.format(key, e), file=sys.stderr)
            install_failed = True
            continue
        state[key] = {'ref': entry['ref'], 'dest': dest_path(entry), 'source': source}
        changed = True
        print('materialized {} from {}@{}'.format(key, entry['repository'], entry['ref']))

    # Keep old targets until replacements succeed; any failed install defers cleanup.
    if not install_failed:
        for key in list(state.keys()):
            if key not in wanted:
                remove_installed(state[key])
                del state[key]
                changed = True
                print('removed {}'.format(key))

    if changed:
        save_state(state)


def main():
    state = load_state()
    while True:
        try:
            sync_once(state)
        except Exception as e:
            print('WARNING: sync cycle failed: {}'.format(e), file=sys.stderr)
        time.sleep(POLL_INTERVAL_SECONDS)


if __name__ == '__main__':
    main()
`
