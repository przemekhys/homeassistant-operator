#!/usr/bin/env bash
set -euo pipefail

# Packages already-built kubectl-ha Linux binaries and the installation guide.
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
version="${VERSION:-dev}"
dist="${DIST_DIR:-$root/dist}"

for arch in amd64 arm64; do
  binary="$dist/kubectl-ha_${version}_linux_${arch}"
  if [[ ! -x "$binary" ]]; then
    echo "missing executable: $binary" >&2
    exit 1
  fi
  stage="$(mktemp -d)"
  trap 'rm -rf "$stage"' EXIT
  cp "$binary" "$stage/kubectl-ha"
  sed \
    -e 's#](verify-signed-releases.md)#](https://przemekhys.github.io/homeassistant-operator/how-to/verify-signed-releases/)#g' \
    -e 's#](troubleshoot.md)#](https://przemekhys.github.io/homeassistant-operator/how-to/troubleshoot/)#g' \
    "$root/docs/how-to/use-ha-cli.md" > "$stage/README.md"
  tar -C "$stage" -czf "$dist/kubectl-ha_${version}_linux_${arch}.tar.gz" kubectl-ha README.md
  rm -rf "$stage"
  trap - EXIT
done
