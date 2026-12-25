#!/usr/bin/env bash
set -euo pipefail

# Packages already-built Linux migration CLI binaries and the guide.
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
version="${VERSION:-dev}"
dist="${DIST_DIR:-"$root/dist"}"

for arch in amd64 arm64; do
  binary="$dist/ha-operator-migrate_${version}_linux_${arch}"
  if [[ ! -x "$binary" ]]; then
    echo "missing executable: $binary" >&2
    exit 1
  fi
done

guide="$dist/migration-guide"
mkdir -p "$guide"
cp "$root/docs/how-to/migrate-existing-instance.md" "$guide/README.md"
cp "$root/docs/how-to/verify-signed-releases.md" "$guide/verify-signed-releases.md"
cp "$root/config/samples/migration/target.yaml" "$guide/target.yaml"
cp "$root/config/samples/migration/migration-input.yaml" "$guide/migration-input.yaml"
cp "$root/config/samples/migration/cli-rbac.yaml" "$guide/cli-rbac.yaml"
cp "$root/config/samples/migration/worker-rbac.yaml" "$guide/worker-rbac.yaml"
"$root/hack/test-migration-guide.sh" "$guide/README.md"
tar -C "$dist" -czf "$dist/ha-operator-migrate_${version}_guide.tar.gz" migration-guide
