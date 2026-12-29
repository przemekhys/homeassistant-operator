#!/usr/bin/env bash
# ha-e2e.sh — run the HA operator E2E scenarios on a disposable three-agent k3d cluster.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"
# shellcheck source=hack/lib-helm.sh
source "$ROOT/hack/lib-helm.sh"

CLUSTER="${HA_E2E_CLUSTER:-ha-operator-e2e}"
IMG="${HA_E2E_IMG:-operator:ha-e2e}"
K3S_VERSION="${K3S_VERSION:-v1.37.4-k3s1}"
CERT_MANAGER_VERSION="${CERT_MANAGER_VERSION:-v1.22.0}"
MEMORY="${HA_E2E_MEMORY:-8g}"
AGENT_MEMORY="${HA_E2E_AGENT_MEMORY:-1g}"
CHART_DIR="${HELM_CHART_DIR:-charts/homeassistant-operator}"
case "$CHART_DIR" in
  /*) ;;
  *) CHART_DIR="$ROOT/$CHART_DIR" ;;
esac
TMPDIR="$(mktemp -d)"
KUBECONFIG_PATH="$TMPDIR/kubeconfig"
CTX="k3d-${CLUSTER}"
export KUBECONFIG="$KUBECONFIG_PATH"

for tool in k3d docker helm kubectl go; do hh_require "$tool"; done

if k3d cluster list | awk 'NR>1 {print $1}' | grep -qx "$CLUSTER"; then
  echo "❌ refusing to reuse existing k3d cluster: $CLUSTER" >&2
  exit 2
fi
if ! docker image inspect "$IMG" >/dev/null 2>&1; then
  echo "❌ operator image not found locally: $IMG" >&2
  exit 2
fi

cleanup() {
  local status=$?
  trap - EXIT INT TERM
  if [ "$status" -ne 0 ]; then
    echo "==> collecting HA E2E diagnostics" >&2
    kubectl --request-timeout=10s get pods -A -o wide >&2 || true
    kubectl --request-timeout=10s get events -A --sort-by=.lastTimestamp 2>/dev/null | tail -80 >&2 || true
  fi
  k3d cluster delete "$CLUSTER" >/dev/null 2>&1 || true
  rm -rf "$TMPDIR"
  exit "$status"
}
trap cleanup EXIT INT TERM

echo "==> Creating disposable k3d cluster $CLUSTER with 1 server and 3 agents"
k3d cluster create "$CLUSTER" \
  --image "rancher/k3s:${K3S_VERSION}" \
  --servers 1 --agents 3 \
  --servers-memory "$MEMORY" --agents-memory "$AGENT_MEMORY" \
  --kubeconfig-update-default=false --kubeconfig-switch-context=false \
  --wait --timeout 5m
k3d kubeconfig get "$CLUSTER" > "$KUBECONFIG_PATH"
chmod 600 "$KUBECONFIG_PATH"
kubectl --kubeconfig "$KUBECONFIG_PATH" --context "$CTX" wait --for=condition=Ready nodes --all --timeout=180s

k3d image import "$IMG" -c "$CLUSTER"
IMG_REPO="${IMG%:*}"
IMG_TAG="${IMG##*:}"
COMMON=(
  "HA_KUBECONFIG=$KUBECONFIG_PATH"
  "HA_CONTEXT=$CTX"
  "HA_K3D_CLUSTER=$CLUSTER"
  "HA_DISRUPTIVE=true"
  "HA_CHART_DIR=$CHART_DIR"
  "HA_IMAGE_REPO=$IMG_REPO"
  "HA_IMAGE_TAG=$IMG_TAG"
)
SHARED_ENV=("${COMMON[@]}" "HA_NAMESPACE=ha-e2e" "HA_RELEASE_A=ha-e2e")

run_ha_test() {
  local name="$1"
  shift
  echo "==> Running $name"
  env "${COMMON[@]}" "$@" go test ./test/e2e -run "^${name}$" -count=1 -v -timeout=15m
}

echo "==> Installing shared HA release ha-e2e"
cat > "$TMPDIR/shared-values.yaml" <<YAML
image:
  repository: ${IMG_REPO}
  tag: "${IMG_TAG}"
  pullPolicy: IfNotPresent
watchNamespaces:
  - ha-e2e
replicaCount: 3
highAvailability:
  enabled: true
webhook:
  enabled: true
  failurePolicy: Fail
affinity:
  nodeAffinity:
    requiredDuringSchedulingIgnoredDuringExecution:
      nodeSelectorTerms:
        - matchExpressions:
            - key: node-role.kubernetes.io/control-plane
              operator: DoesNotExist
YAML
helm install ha-e2e "$CHART_DIR" \
  --namespace ha-e2e --create-namespace \
  --kubeconfig "$KUBECONFIG_PATH" --kube-context "$CTX" \
  --values "$TMPDIR/shared-values.yaml" --wait --timeout 5m

env "${SHARED_ENV[@]}" HA_ADMISSION_TEST=true go test ./test/e2e -run '^TestHAAdmission$' -count=1 -v -timeout=3m
env "${SHARED_ENV[@]}" HA_POLICY_TEST=true go test ./test/e2e -run '^TestHAAdmissionPolicy$' -count=1 -v -timeout=5m
run_ha_test TestHALeaderFailover "${SHARED_ENV[@]}" HA_FAILOVER_TEST=true HA_ADMISSION_TEST=true
run_ha_test TestHAWebhookCertificates "${SHARED_ENV[@]}" HA_CERT_TEST=true HA_CERT_PROVIDER=self-managed

echo "==> Installing second release for Lease isolation check"
helm install ha-iso "$CHART_DIR" --namespace ha-e2e --skip-crds \
  --kubeconfig "$KUBECONFIG_PATH" --kube-context "$CTX" \
  --set image.repository="$IMG_REPO" --set image.tag="$IMG_TAG" \
  --set webhook.enabled=false --wait --timeout 3m
run_ha_test TestHALeaderIsolation "${COMMON[@]}" HA_ISOLATION_TEST=true \
  HA_NAMESPACE=ha-e2e HA_RELEASE_A=ha-e2e HA_RELEASE_B=ha-iso

run_ha_test TestHAWebhookCertificateColdStart "${COMMON[@]}" \
  HA_COLD_START_TEST=true HA_CERT_PROVIDER=self-managed \
  HA_NAMESPACE=ha-cold-sm-e2e HA_RELEASE_A=ha-cold-sm

echo "==> Installing cert-manager ${CERT_MANAGER_VERSION}"
kubectl --kubeconfig "$KUBECONFIG_PATH" --context "$CTX" apply -f \
  "https://github.com/cert-manager/cert-manager/releases/download/${CERT_MANAGER_VERSION}/cert-manager.yaml" >/dev/null
for deployment in cert-manager cert-manager-webhook cert-manager-cainjector; do
  kubectl --kubeconfig "$KUBECONFIG_PATH" --context "$CTX" -n cert-manager wait \
    --for=condition=Available "deployment/$deployment" --timeout=300s
done
run_ha_test TestHAWebhookCertificateColdStart "${COMMON[@]}" \
  HA_COLD_START_TEST=true HA_CERT_PROVIDER=cert-manager \
  HA_NAMESPACE=ha-cold-cm-e2e HA_RELEASE_A=ha-cold-cm

run_ha_test TestHASchedulingDisruption "${COMMON[@]}" HA_DISRUPTION_TEST=true \
  HA_NAMESPACE=ha-sched-e2e HA_RELEASE_A=ha-sched

run_ha_test TestHAUpgrade "${COMMON[@]}" HA_UPGRADE_TEST=true \
  HA_NAMESPACE=ha-upg-e2e

echo "✅ HA E2E suite passed"
