#!/usr/bin/env bash
# Validates the signed checksums manifest against downloaded kubectl-ha assets.
# The manifest is the existing three-column format:
#   <sha256-digest>  <artifact-type>  <artifact-reference>
set -euo pipefail

checksums="${1:?usage: $0 <checksums.txt> <version> [asset-dir]}"
version="${2:?usage: $0 <checksums.txt> <version> [asset-dir]}"
assets="${3:-.}"

[[ -f "$checksums" ]] || { echo "checksums manifest not found: $checksums" >&2; exit 1; }

count_type() { awk -v t="$1" '$2 == t { n++ } END { print n + 0 }' "$checksums"; }

[[ "$(count_type kubectl-ha-cli)" -eq 2 ]] || {
  echo "expected exactly two kubectl-ha-cli entries" >&2; exit 1; }
[[ "$(count_type kubectl-ha-archive)" -eq 2 ]] || {
  echo "expected exactly two kubectl-ha-archive entries" >&2; exit 1; }

for arch in amd64 arm64; do
  expected="kubectl-ha_${version}_linux_${arch}"
  awk -v t="kubectl-ha-cli" -v ref="$expected" '$2 == t && $3 == ref { found = 1 } END { exit !found }' "$checksums" || {
    echo "checksums manifest lacks $expected" >&2; exit 1; }
  archive="${expected}.tar.gz"
  awk -v t="kubectl-ha-archive" -v ref="$archive" '$2 == t && $3 == ref { found = 1 } END { exit !found }' "$checksums" || {
    echo "checksums manifest lacks $archive" >&2; exit 1; }
  [[ -s "$assets/$archive" ]] || { echo "missing kubectl-ha archive: $assets/$archive" >&2; exit 1; }
  archive_entries="$(tar -tzf "$assets/$archive")"
  grep -Fxq "kubectl-ha" <<<"$archive_entries" || {
    echo "archive lacks kubectl-ha executable: $assets/$archive" >&2; exit 1; }
  grep -Fxq "README.md" <<<"$archive_entries" || {
    echo "archive lacks README.md: $assets/$archive" >&2; exit 1; }
done

# Verify every kubectl-ha entry exactly once against the downloaded bytes.
awk '$2 == "kubectl-ha-cli" || $2 == "kubectl-ha-archive" { print substr($1, 8) "  " $3 }' "$checksums" | (
  cd "$assets"
  sha256sum -c -
)

echo "✅ kubectl-ha assets match the signed checksums manifest for ${version}"
