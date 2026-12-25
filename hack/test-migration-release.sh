#!/usr/bin/env bash
# Validates the signed checksums manifest against downloaded migration assets.
# The manifest is the existing three-column format:
#   <sha256-digest>  <artifact-type>  <artifact-reference>
set -euo pipefail

checksums="${1:?usage: $0 <checksums.txt> <version> [asset-dir]}"
version="${2:?usage: $0 <checksums.txt> <version> [asset-dir]}"
assets="${3:-.}"

file="$assets/checksums.txt"
[[ -f "$checksums" ]] || { echo "checksums manifest not found: $checksums" >&2; exit 1; }

count_type() { awk -v t="$1" '$2 == t { n++ } END { print n + 0 }' "$checksums"; }

[[ "$(count_type migration-cli)" -eq 2 ]] || {
  echo "expected exactly two migration-cli entries" >&2; exit 1; }
[[ "$(count_type migration-guide)" -eq 1 ]] || {
  echo "expected exactly one migration-guide entry" >&2; exit 1; }

for arch in amd64 arm64; do
  expected="ha-operator-migrate_${version}_linux_${arch}"
  awk -v t="migration-cli" -v ref="$expected" '$2 == t && $3 == ref { found = 1 } END { exit !found }' "$checksums" || {
    echo "checksums manifest lacks $expected" >&2; exit 1; }
done
guide="ha-operator-migrate_${version}_guide.tar.gz"
awk -v t="migration-guide" -v ref="$guide" '$2 == t && $3 == ref { found = 1 } END { exit !found }' "$checksums" || {
  echo "checksums manifest lacks $guide" >&2; exit 1; }

# Verify every migration entry exactly once against the downloaded bytes.
awk '$2 == "migration-cli" || $2 == "migration-guide" { print substr($1, 8) "  " $3 }' "$checksums" | (
  cd "$assets"
  sha256sum -c -
)

echo "✅ migration assets match the signed checksums manifest for ${version}"
