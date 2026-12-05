#!/usr/bin/env bash
set -euo pipefail

# Verifies migration's default-off -> enabled Helm upgrade on a disposable k3d
# cluster. It intentionally does not claim N-1 compatibility; use helm-e2e.sh
# with HELM_REGISTRY for that published-chart upgrade gate.
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cluster="${HELM_MIGRATION_CONFIG_CLUSTER:-helm-migration-config-e2e}"
namespace="${HELM_MIGRATION_CONFIG_NAMESPACE:-homeassistant-operator-system}"
release="${HELM_MIGRATION_CONFIG_RELEASE:-ha-operator}"
image="${IMG:-homeassistant-operator:helm-migration-config-e2e}"
k3s_version="${K3S_VERSION:-v1.37.2-k3s1}"
workdir="$(mktemp -d "${TMPDIR:-/tmp}/ha-helm-migration-config.XXXXXX")"
kubeconfig="$workdir/kubeconfig"

for command in k3d docker helm kubectl; do
  command -v "$command" >/dev/null || { echo "$command is required" >&2; exit 1; }
done

cleanup() {
  k3d cluster delete "$cluster" >/dev/null 2>&1 || true
  rm -rf "$workdir"
}
trap cleanup EXIT INT TERM

k3d cluster delete "$cluster" >/dev/null 2>&1 || true
k3d cluster create "$cluster" --image "rancher/k3s:$k3s_version" --agents 0 --wait --timeout 5m
k3d kubeconfig get "$cluster" >"$kubeconfig"
# k3d may emit 0.0.0.0 as the API bind address. It is valid for listening but
# not for a client connection; keep the isolated config and use loopback.
sed -i 's#https://0\.0\.0\.0:#https://127.0.0.1:#g' "$kubeconfig"
export KUBECONFIG="$kubeconfig"

make -C "$root" docker-build IMG="$image" >/dev/null
k3d image import "$image" -c "$cluster"

deployment=""
operator_deployment() {
  kubectl -n "$namespace" get deployment -l control-plane=controller-manager \
    -o jsonpath='{.items[0].metadata.name}'
}
assert_execution_enabled() {
  [[ -n "$deployment" ]] || deployment="$(operator_deployment)"
  local expected="$1"
  local actual
  actual="$(kubectl -n "$namespace" get deployment "$deployment" -o jsonpath='{.spec.template.spec.containers[0].env[?(@.name=="MIGRATION_EXECUTION_ENABLED")].value}')"
  [[ "$actual" == "$expected" ]] || {
    echo "MIGRATION_EXECUTION_ENABLED=$actual, want $expected" >&2
    exit 1
  }
}

helm install "$release" "$root/charts/homeassistant-operator" \
  --namespace "$namespace" --create-namespace \
  --set image.repository="${image%:*}" --set image.tag="${image##*:}" --set image.pullPolicy=IfNotPresent \
  --wait --timeout 180s
kubectl wait --for=condition=Available deployment -l control-plane=controller-manager -n "$namespace" --timeout=180s
kubectl get crd homeassistantmigrations.ha.homeassistant.io >/dev/null
assert_execution_enabled false

helm upgrade "$release" "$root/charts/homeassistant-operator" \
  --namespace "$namespace" \
  --set image.repository="${image%:*}" --set image.tag="${image##*:}" --set image.pullPolicy=IfNotPresent \
  --set migration.execution.enabled=true \
  --wait --timeout 180s
kubectl rollout status "deployment/$deployment" -n "$namespace" --timeout=180s
kubectl get crd homeassistantmigrations.ha.homeassistant.io >/dev/null
assert_execution_enabled true

echo "PASS: disposable k3d Helm migration configuration upgrade (default-off -> enabled)"
