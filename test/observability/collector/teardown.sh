#!/usr/bin/env bash
# Remove only the dedicated, owned E2E namespace and its owned binding.
set -euo pipefail
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
require_tools kubectl
require_owned_namespace

binding="otel-e2e-${E2E_NAMESPACE}-read-operator-metrics"
owner="$(kubectl --context "$E2E_CONTEXT" get clusterrolebinding "$binding" -o jsonpath='{.metadata.labels.app\.kubernetes\.io/managed-by}' 2>/dev/null || true)"
if [ "$owner" = "otel-collector-e2e" ]; then
  kubectl --context "$E2E_CONTEXT" delete clusterrolebinding "$binding"
fi
kubectl --context "$E2E_CONTEXT" delete namespace "$E2E_NAMESPACE" --ignore-not-found
echo "E2E fixture removed"
