#!/usr/bin/env bash
# verify-chart-negative.sh — assert invalid chart configurations fail before apply.
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"
# shellcheck source=hack/lib-helm.sh
source "$ROOT/hack/lib-helm.sh"
hh_require helm
chart="$ROOT/${HELM_CHART_DIR}"

fail_case() {
  local desc="$1" pattern="$2"
  shift 2
  local out rc
  set +e
  out="$(helm template negative-check "$chart" "$@" 2>&1)"
  rc=$?
  set -e
  if [ "$rc" -eq 0 ]; then
    echo "❌ ${desc}: helm template unexpectedly succeeded" >&2
    return 1
  fi
  if ! printf '%s\n' "$out" | grep -qF -- "$pattern"; then
    echo "❌ ${desc}: expected error containing '$pattern', got:" >&2
    printf '%s\n' "$out" >&2
    return 1
  fi
  echo "✅ ${desc}"
}

fail_case "schema rejects webhook.port above range" "maximum" --set webhook.port=70000
fail_case "schema rejects webhook.port below range" "minimum" --set webhook.port=0
fail_case "template rejects webhook port colliding with health probe" "webhook.port conflicts with the fixed health probe port 8081" --set webhook.port=8081
fail_case "template rejects malformed metrics.bindAddress" "metrics.bindAddress must use host:port form" --set metrics.enabled=true --set metrics.bindAddress=localhost
fail_case "template rejects webhook port colliding with actual metrics bind port" "webhook.port 9123 conflicts with metrics.bindAddress port 9123" --set metrics.enabled=true --set metrics.bindAddress=:9123 --set metrics.port=9123 --set webhook.port=9123
fail_case "HA profile rejects replicaCount mismatch" "highAvailability.enabled requires replicaCount=3, got 2" --set highAvailability.enabled=true --set replicaCount=2
fail_case "schema rejects unknown traces protocol" "must be one of" --set telemetry.traces.enabled=true --set telemetry.traces.endpoint=https://collector.example:4317 --set telemetry.traces.protocol=http/json
fail_case "template rejects enabled traces without endpoint" "telemetry.traces.endpoint is required" --set telemetry.traces.enabled=true
fail_case "template rejects plaintext traces without explicit opt-in" "must use https unless insecure" --set telemetry.traces.enabled=true --set telemetry.traces.endpoint=http://collector.example:4317
fail_case "template rejects http traces endpoint without a path" "must include a path" --set telemetry.traces.enabled=true --set telemetry.traces.protocol=http/protobuf --set telemetry.traces.endpoint=https://collector.example:4318
fail_case "template rejects credentials in trace endpoint" "must not contain credentials" --set telemetry.traces.enabled=true --set telemetry.traces.endpoint=https://user:pass@collector.example:4317
fail_case "template rejects export batch larger than queue" "no greater than maxQueueSize" --set telemetry.traces.enabled=true --set telemetry.traces.endpoint=https://collector.example:4317 --set telemetry.traces.batch.maxQueueSize=10 --set telemetry.traces.batch.maxExportBatchSize=11
fail_case "schema rejects negative sampler ratio" "minimum" --set telemetry.traces.enabled=true --set telemetry.traces.endpoint=https://collector.example:4317 --set-json 'telemetry.traces.sampler={"ratio":-0.1}'
fail_case "HA profile rejects empty hostname podAffinity selector" "highAvailability.enabled conflicts with a required podAffinity term" --set highAvailability.enabled=true --set replicaCount=3 --set-json 'affinity={"podAffinity":{"requiredDuringSchedulingIgnoredDuringExecution":[{"topologyKey":"kubernetes.io/hostname","labelSelector":{}}]}}'

# Existing values without a highAvailability map must still render as disabled.
helm template old-values "$chart" --set-json 'highAvailability=null' >/dev/null
echo "✅ absent highAvailability map remains disabled"
