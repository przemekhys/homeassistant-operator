#!/usr/bin/env bash
# Validates that a release directory contains the complete migration CLI
# package: both Linux binaries and the guide archive.
set -euo pipefail

version="${1:?usage: $0 <version> [dist-dir]}"
dist="${2:-dist}"

for arch in amd64 arm64; do
  binary="${dist}/ha-operator-migrate_${version}_linux_${arch}"
  [[ -x "$binary" ]] || { echo "missing executable: $binary" >&2; exit 1; }
  [[ "$(stat -c %s "$binary")" -gt 0 ]] || { echo "empty executable: $binary" >&2; exit 1; }
done

guide="${dist}/ha-operator-migrate_${version}_guide.tar.gz"
[[ -s "$guide" ]] || { echo "missing guide archive: $guide" >&2; exit 1; }

for entry in \
  migration-guide/README.md \
  migration-guide/resolve-unknown-migration-outcome.md \
  migration-guide/explanation/migration.md \
  migration-guide/target.yaml \
  migration-guide/migration-input.yaml \
  migration-guide/cli-rbac.yaml \
  migration-guide/worker-rbac.yaml; do
  tar -tzf "$guide" | grep -Fxq "$entry" || {
    echo "guide archive lacks $entry" >&2
    exit 1
  }
done

grep -Fq "kind: HomeAssistantConfiguration" <(tar -xzOf "$guide" migration-guide/target.yaml) || {
  echo "target sample lacks the required HomeAssistantConfiguration" >&2
  exit 1
}

echo "✅ migration package complete for ${version} (linux/amd64, linux/arm64, guide)"
