#!/usr/bin/env bash
# verify-signatures.sh — local reproduction of the release pipeline's signature
# checks (docs/how-to/verify-signed-releases.md).
#
# Verifies, for one published version tag: the container image signature, the
# Helm chart OCI artifact signature, and the signed checksums.txt.sigstore.json
# attached to the GitHub Release. It also validates the release installation
# manifest and published CLI assets against the signed checksums, all pinned to
# the release workflow identity.
#
# Requires: cosign, gh, crane (or skopeo) to resolve the image manifest digest.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
REPO="${REPO:-przemekhys/homeassistant-operator}"
REGISTRY="${REGISTRY:-ghcr.io}"
IMAGE="${REGISTRY}/${REPO}"
CHART_REF="oci://${REGISTRY}/$(echo "${REPO%%/*}" | tr '[:upper:]' '[:lower:]')/charts/homeassistant-operator"
IDENTITY_REGEXP="https://github.com/${REPO}/\\.github/workflows/release\\.yml@refs/tags/.*"
ISSUER="https://token.actions.githubusercontent.com"

usage() {
  echo "Usage: $0 <version-tag>" >&2
  echo "Example: $0 v0.7.0" >&2
  exit 2
}

[ $# -eq 1 ] || usage
VERSION="$1"

for t in cosign gh crane; do
  command -v "$t" >/dev/null 2>&1 || { echo "❌ required tool not found: $t" >&2; exit 2; }
done

# Registry tags carry no leading "v": docker/metadata-action's {{version}}
# pattern strips it, so git tag v1.2.0 publishes image tag 1.2.0. The GitHub
# Release, in contrast, is still named v1.2.0.
IMAGE_TAG="${VERSION#v}"
KUBECTL_HA_INTRODUCED_VERSION="${KUBECTL_HA_INTRODUCED_VERSION:-1.10.0}"
version_ge() {
  local minimum="${1#v}"
  local current="${2#v}"
  local IFS=.
  local -a minimum_parts current_parts
  read -r -a minimum_parts <<<"${minimum%%-*}"
  read -r -a current_parts <<<"${current%%-*}"
  for i in 0 1 2; do
    local expected="${minimum_parts[$i]:-0}"
    local actual="${current_parts[$i]:-0}"
    if ((10#$actual > 10#$expected)); then return 0; fi
    if ((10#$actual < 10#$expected)); then return 1; fi
  done
  return 0
}
HAS_KUBECTL_HA=false
if version_ge "$KUBECTL_HA_INTRODUCED_VERSION" "$IMAGE_TAG"; then
  HAS_KUBECTL_HA=true
fi

echo "==> Verifying container image ${IMAGE}:${IMAGE_TAG}"
IMAGE_DIGEST="$(crane digest "${IMAGE}:${IMAGE_TAG}")"
cosign verify \
  --certificate-identity-regexp "$IDENTITY_REGEXP" \
  --certificate-oidc-issuer "$ISSUER" \
  "${IMAGE}@${IMAGE_DIGEST}"

echo "==> Verifying Helm chart ${CHART_REF}:${VERSION#v}"
CHART_DIGEST="$(crane digest "${CHART_REF#oci://}:${VERSION#v}")"
cosign verify \
  --certificate-identity-regexp "$IDENTITY_REGEXP" \
  --certificate-oidc-issuer "$ISSUER" \
  "${CHART_REF#oci://}@${CHART_DIGEST}"

echo "==> Verifying checksums.txt bundle and release assets from the ${VERSION} GitHub Release"
WORKDIR="$(mktemp -d)"
trap 'rm -rf "$WORKDIR"' EXIT
download_args=(-p 'install.yaml' -p 'checksums.txt*' -p 'ha-operator-migrate_*')
if [[ "$HAS_KUBECTL_HA" == "true" ]]; then
  download_args+=(-p 'kubectl-ha_*')
fi
gh release download "$VERSION" --repo "$REPO" "${download_args[@]}" --dir "$WORKDIR"
cosign verify-blob \
  --bundle "$WORKDIR/checksums.txt.sigstore.json" \
  --certificate-identity-regexp "$IDENTITY_REGEXP" \
  --certificate-oidc-issuer "$ISSUER" \
  "$WORKDIR/checksums.txt"
awk '$2 == "kustomize-manifest" && $3 == "install.yaml" { print substr($1, 8) "  install.yaml"; found = 1 } END { exit !found }' \
  "$WORKDIR/checksums.txt" | (cd "$WORKDIR" && sha256sum -c -)
"$root/hack/test-migration-release.sh" "$WORKDIR/checksums.txt" "$IMAGE_TAG" "$WORKDIR"
if [[ "$HAS_KUBECTL_HA" == "true" ]]; then
  "$root/hack/test-kubectl-ha-release.sh" "$WORKDIR/checksums.txt" "$IMAGE_TAG" "$WORKDIR"
else
  echo "==> Skipping kubectl-ha asset validation for release before ${KUBECTL_HA_INTRODUCED_VERSION}"
fi

ARCH=""
if [[ "$(uname -s)" == "Linux" ]]; then
  case "$(uname -m)" in
    x86_64|amd64) ARCH=amd64 ;;
    aarch64|arm64) ARCH=arm64 ;;
  esac
fi
if [[ -n "$ARCH" ]]; then
  CLI="$WORKDIR/ha-operator-migrate_${IMAGE_TAG}_linux_${ARCH}"
  chmod +x "$CLI"
  echo "==> Smoke-testing the published ${ARCH} migration CLI"
  "$CLI" version --output json
  "$CLI" --help >/dev/null
  if [[ "$HAS_KUBECTL_HA" == "true" ]]; then
    KUBECTL_HA_CLI="$WORKDIR/kubectl-ha_${IMAGE_TAG}_linux_${ARCH}"
    chmod +x "$KUBECTL_HA_CLI"
    echo "==> Smoke-testing the published ${ARCH} kubectl-ha plugin"
    "$KUBECTL_HA_CLI" --help >/dev/null
  else
    echo "==> Skipping kubectl-ha plugin execution for release before ${KUBECTL_HA_INTRODUCED_VERSION}"
  fi
else
  echo "==> Skipping CLI execution on unsupported host platform"
fi

kubectl_ha_summary=""
if [[ "$HAS_KUBECTL_HA" == "true" ]]; then
  kubectl_ha_summary=", kubectl-ha plugin assets"
fi
echo "✅ all signatures verified for ${VERSION} (image, chart, checksums bundle, installation manifest, migration CLI assets${kubectl_ha_summary})."
