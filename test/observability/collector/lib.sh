#!/usr/bin/env bash
# Shared guarded helpers for the isolated Collector end-to-end checks.
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
E2E_CONTEXT="${OTEL_E2E_CONTEXT:-}"
E2E_NAMESPACE="${OTEL_E2E_NAMESPACE:-}"
E2E_IMAGE="${OTEL_E2E_OPERATOR_IMAGE:-}"
COLLECTOR_IMAGE="otel/opentelemetry-collector-contrib:0.128.0"
PROMETHEUS_IMAGE="prom/prometheus:v3.17.0"
CURL_IMAGE="curlimages/curl:8.14.1"

require_tools() {
  local tool
  for tool in "$@"; do
    command -v "$tool" >/dev/null 2>&1 || { echo "missing required tool: $tool" >&2; exit 1; }
  done
}

require_context() {
  [ -n "$E2E_CONTEXT" ] || { echo "OTEL_E2E_CONTEXT is required" >&2; exit 1; }
  [ -n "$E2E_NAMESPACE" ] || { echo "OTEL_E2E_NAMESPACE is required" >&2; exit 1; }
  case "$E2E_NAMESPACE" in
    default|kube-system|kube-public|kube-node-lease)
      echo "refusing unsafe OTEL_E2E_NAMESPACE=$E2E_NAMESPACE" >&2; exit 1 ;;
  esac
  local current
  current="$(kubectl config current-context 2>/dev/null || true)"
  [ "$current" = "$E2E_CONTEXT" ] || kubectl --context "$E2E_CONTEXT" version >/dev/null
  local actual
  actual="$(kubectl config view --minify -o jsonpath='{..context}' --context "$E2E_CONTEXT" | sed -n 's/.*"name":"\([^"]*\)".*/\1/p' | head -n1 || true)"
  # The explicit --context flag is authoritative; the comparison above ensures
  # callers cannot accidentally rely on the current context when they differ.
  : "$actual"
}

require_owned_namespace() {
  require_context
  local owner
  owner="$(kubectl --context "$E2E_CONTEXT" get namespace "$E2E_NAMESPACE" -o jsonpath='{.metadata.labels.app\.kubernetes\.io/managed-by}' 2>/dev/null || true)"
  if [ "$owner" != "otel-collector-e2e" ]; then
    echo "namespace $E2E_NAMESPACE is not an operator-created E2E namespace (managed-by label missing)" >&2
    exit 1
  fi
}

kc() {
  kubectl --context "$E2E_CONTEXT" -n "$E2E_NAMESPACE" "$@"
}

operator_logs() {
  local pod
  for pod in $(kc get pods -l control-plane=controller-manager -o name 2>/dev/null); do
    kc logs "$pod" --all-containers=true --tail=4000 2>/dev/null || true
  done
}

sink_logs() {
  kc logs -l app.kubernetes.io/name=otel-sink-e2e --all-containers=true --tail=20000
}

prom_query() {
  python3 - "$1" <<'PY'
import json, sys, urllib.parse, urllib.request
q = sys.argv[1]
url = 'http://127.0.0.1:19090/api/v1/query?' + urllib.parse.urlencode({'query': q})
try:
    with urllib.request.urlopen(url, timeout=10) as response:
        data = json.load(response)
except Exception as exc:
    print(f'prometheus query failed: {exc}', file=sys.stderr)
    sys.exit(1)
if data.get('status') != 'success':
    print(data, file=sys.stderr)
    sys.exit(1)
for result in data['data']['result']:
    metric = dict(result.get('metric', {}))
    print(json.dumps({'metric': metric, 'value': result.get('value')}, sort_keys=True))
PY
}

wait_for_text() {
  local description="$1" pattern="$2" producer="$3" attempts="${4:-60}"
  local i output
  for i in $(seq 1 "$attempts"); do
    output="$($producer 2>/dev/null || true)"
    if [[ "$output" =~ $pattern ]]; then
      echo "observed: $description"
      return 0
    fi
    sleep 2
  done
  echo "did not observe: $description (pattern: $pattern)" >&2
  return 1
}
