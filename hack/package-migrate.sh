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
# The packaged guide has a different layout from the documentation site.
mkdir -p "$guide/explanation"
sed 's|../explanation/migration.md|explanation/migration.md|g' \
  "$guide/README.md" > "$guide/README.md.tmp"
mv "$guide/README.md.tmp" "$guide/README.md"
sed \
  -e 's|../how-to/migrate-existing-instance.md|../README.md|g' \
  -e 's|../reference/compatibility.md|https://przemekhys.github.io/homeassistant-operator/reference/compatibility/|g' \
  "$root/docs/explanation/migration.md" > "$guide/explanation/migration.md"
sed \
  -e 's|migrate-existing-instance.md|README.md|g' \
  -e 's|../explanation/migration.md|explanation/migration.md|g' \
  "$root/docs/how-to/resolve-unknown-migration-outcome.md" > "$guide/resolve-unknown-migration-outcome.md"
cp "$root/docs/how-to/verify-signed-releases.md" "$guide/verify-signed-releases.md"
cp "$root/config/samples/migration/target.yaml" "$guide/target.yaml"
cp "$root/config/samples/migration/migration-input.yaml" "$guide/migration-input.yaml"
cp "$root/config/samples/migration/cli-rbac.yaml" "$guide/cli-rbac.yaml"
cp "$root/config/samples/migration/worker-rbac.yaml" "$guide/worker-rbac.yaml"
"$root/hack/test-migration-guide.sh" "$guide/README.md"
tar -C "$dist" -czf "$dist/ha-operator-migrate_${version}_guide.tar.gz" migration-guide
