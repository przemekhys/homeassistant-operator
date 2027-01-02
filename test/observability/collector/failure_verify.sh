#!/usr/bin/env bash
# Verify operator independence from Collector/backend availability, restart,
# three replicas and leader election boundaries.
set -euo pipefail
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
require_tools kubectl
require_owned_namespace

ready_pods() {
  kc get pods -l control-plane=controller-manager \
    -o jsonpath='{range .items[*]}{.status.conditions[?(@.type=="Ready")].status}{"\n"}{end}' \
    | grep -c '^True$' || true
}
wait_three_ready() {
  local i
  for i in $(seq 1 90); do
    [ "$(ready_pods)" -ge 3 ] && return 0
    sleep 2
  done
  echo "three operator replicas did not become Ready" >&2
  return 1
}
wait_three_ready
kc rollout status deployment/prometheus-e2e --timeout=2m >/dev/null
kc rollout status deployment/otel-sink-e2e --timeout=2m >/dev/null

# Leader election must have an active holder and three replicas must coexist.
kc get lease a26346d9.homeassistant.io >/dev/null
kc get lease a26346d9.homeassistant.io -o jsonpath='{.spec.holderIdentity}' | grep -q . || {
  echo "leader election lease has no holder" >&2; exit 1;
}

# Collector completely unavailable: work, webhooks and readiness must continue.
kc scale deployment/otel-collector-gateway --replicas=0 >/dev/null
wait_three_ready
cat > /tmp/opencode/e2e-webhook-check.yaml <<YAML
apiVersion: ha.homeassistant.io/v1
kind: HomeAssistantConfiguration
metadata:
  name: e2e-config-readiness
  namespace: $E2E_NAMESPACE
spec:
  homeAssistantRef: {name: missing-home}
  configuration: "homeassistant:\n  name: E2E\n"
YAML
kc apply --dry-run=server -f /tmp/opencode/e2e-webhook-check.yaml >/dev/null
kc patch homeassistantconfiguration e2e-config --type merge -p '{"metadata":{"annotations":{"ha.homeassistant.io/e2e-trigger":"collector-down"}}}' >/dev/null
sleep 3
wait_three_ready

# Export errors must be diagnosable without raw error text flooding logs. The
# handler is rate-limited per replica; inspect only the recent window after the
# Collector outage (historical lines from earlier test phases must not count).
sleep 35
count="$(for pod in $(kc get pods -l control-plane=controller-manager -o name); do
  kc logs "$pod" --all-containers=true --since=35s 2>/dev/null || true
done | grep -c 'telemetry_export_failed' || true)"
[ "$count" -ge 1 ] || { echo "telemetry export failure was not diagnosable in bounded logs" >&2; exit 1; }
[ "$count" -le 12 ] || { echo "telemetry export errors flooded logs ($count lines in 35s)" >&2; exit 1; }

# Restart the operator and force a leader transition while export is unavailable.
kc rollout restart deployment/homeassistant-operator >/dev/null
kc rollout status deployment/homeassistant-operator --timeout=4m >/dev/null
wait_three_ready
leader_pod="$(kc get pods -l control-plane=controller-manager -o jsonpath='{.items[0].metadata.name}')"
kc delete pod "$leader_pod" --wait=false >/dev/null
wait_three_ready
kc get lease a26346d9.homeassistant.io -o jsonpath='{.spec.holderIdentity}' | grep -q . || {
  echo "leader election lease lost holder after restart" >&2; exit 1;
}

# Backend unavailable while the Collector stays up: still no blocking.
kc scale deployment/otel-collector-gateway --replicas=1 >/dev/null
kc rollout status deployment/otel-collector-gateway --timeout=2m >/dev/null
kc scale deployment/prometheus-e2e --replicas=0 >/dev/null
kc scale deployment/otel-sink-e2e --replicas=0 >/dev/null
sleep 3
wait_three_ready
kc apply --dry-run=server -f - >/dev/null <<YAML
apiVersion: ha.homeassistant.io/v1
kind: HomeAssistantConfiguration
metadata:
  name: e2e-webhook-while-collector-unavailable
  namespace: $E2E_NAMESPACE
spec:
  homeAssistantRef: {name: missing-home}
  configuration: "homeassistant:\n  name: E2E\n"
YAML
# Restore the fixture for later checks.
kc scale deployment/prometheus-e2e --replicas=1 >/dev/null
kc scale deployment/otel-sink-e2e --replicas=1 >/dev/null
kc rollout status deployment/prometheus-e2e --timeout=3m >/dev/null
kc rollout status deployment/otel-sink-e2e --timeout=3m >/dev/null
echo "failure, restart, replica and leader-election checks passed"
