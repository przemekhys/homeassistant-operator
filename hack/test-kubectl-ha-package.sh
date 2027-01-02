#!/usr/bin/env bash
# Validates that a build directory contains the complete kubectl-ha package:
# both Linux binaries and both platform archives with the executable and guide.
set -euo pipefail

version="${1:?usage: $0 <version> [dist-dir]}"
dist="${2:-dist}"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

for arch in amd64 arm64; do
  binary="${dist}/kubectl-ha_${version}_linux_${arch}"
  [[ -x "$binary" ]] || { echo "missing executable: $binary" >&2; exit 1; }
  [[ "$(stat -c %s "$binary")" -gt 0 ]] || { echo "empty executable: $binary" >&2; exit 1; }

  archive="${dist}/kubectl-ha_${version}_linux_${arch}.tar.gz"
  [[ -s "$archive" ]] || { echo "missing archive: $archive" >&2; exit 1; }
  archive_entries="$(tar -tzf "$archive")"
  grep -Fxq "kubectl-ha" <<<"$archive_entries" || {
    echo "archive lacks kubectl-ha executable: $archive" >&2
    exit 1
  }
  grep -Fxq "README.md" <<<"$archive_entries" || {
    echo "archive lacks README.md: $archive" >&2
    exit 1
  }
  platform_dir="$tmp/${arch}"
  mkdir -p "$platform_dir"
  tar -xzf "$archive" -C "$platform_dir"
  [[ -x "$platform_dir/kubectl-ha" ]] || {
    echo "archive executable is not executable: $archive" >&2
    exit 1
  }
  grep -Fq "kubectl ha" "$platform_dir/README.md" || {
    echo "archive README lacks kubectl ha instructions: $archive" >&2
    exit 1
  }
  if grep -Fq "](verify-signed-releases.md)" "$platform_dir/README.md" ||
    grep -Fq "](troubleshoot.md)" "$platform_dir/README.md"; then
    echo "archive README contains links that do not resolve after extraction: $archive" >&2
    exit 1
  fi
done

echo "✅ kubectl-ha package complete for ${version} (linux/amd64, linux/arm64, archives)"
