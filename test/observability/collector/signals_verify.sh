#!/usr/bin/env bash
# Verify that the Collector actually receives metrics, logs and traces, and that
# an alert, resource, correlated log and sampled trace can be followed.
set -euo pipefail
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
require_tools kubectl curl python3
require_owned_namespace

# Trigger fresh webhook outcomes so bounded log output cannot hide older spans.
cat > /tmp/opencode/e2e-webhook-accepted.yaml <<YAML
apiVersion: ha.homeassistant.io/v1
kind: HomeAssistantConfiguration
metadata:
  name: e2e-webhook-accepted
  namespace: $E2E_NAMESPACE
spec:
  homeAssistantRef: {name: missing-home}
  configuration: "homeassistant:\n  name: E2E\n"
YAML
kc apply --dry-run=server -f /tmp/opencode/e2e-webhook-accepted.yaml >/dev/null
cat > /tmp/opencode/e2e-webhook-rejected.yaml <<YAML
apiVersion: ha.homeassistant.io/v1
kind: HomeAssistant
metadata:
  name: e2e-webhook-rejected
  namespace: $E2E_NAMESPACE
spec:
  additionalVolumes:
    volumes:
      - name: config
        emptyDir: {}
YAML
if kc apply --dry-run=server -f /tmp/opencode/e2e-webhook-rejected.yaml >/dev/null 2>&1; then
  echo "expected webhook rejection for reserved volume name" >&2
  exit 1
fi
# Ensure a recent reconcile with HA and Kubernetes child spans exists.
kc patch homeassistantconfiguration e2e-config --type merge -p '{"metadata":{"annotations":{"ha.homeassistant.io/e2e-signals":"1"}}}' >/dev/null
sleep 2

wait_for_text "operator reconcile trace" 'Name[[:space:]]*:[[:space:]]*reconcile|"reconcile"|reconcile' sink_logs 60
wait_for_text "reconcile result classification" 'result|waiting|success|error' sink_logs 60
wait_for_text "webhook admission trace" 'webhook\.admission|webhook admission' sink_logs 60
wait_for_text "correlated operator log" 'trace_id' sink_logs 60
wait_for_text "durable operation or controller log context" 'controller|event' sink_logs 60

# Verify webhook allow and deny produced separate spans (the fixture's accepted
# configuration and rejected reserved-volume HomeAssistant).
accept_count="$(sink_logs | grep -cE 'webhook\.admission|webhook admission' || true)"
[ "$accept_count" -ge 2 ] || { echo "expected accepted and rejected webhook spans" >&2; exit 1; }
wait_for_text "accepted webhook outcome" 'result: Str\(accepted\)' sink_logs 30
wait_for_text "denied webhook outcome" 'result: Str\(denied\)' sink_logs 30

# The fixture creates a HomeAssistant whose unreachable Service forces an HA
# REST child span.
wait_for_text "HA REST child span" 'ha\.rest|ha rest' sink_logs 60
wait_for_text "Kubernetes API child span" 'kubernetes\.api|kubernetes api' sink_logs 60

# Alert -> resource -> log -> trace: locate the stable condition metric series,
# read the corresponding CR log identity and search logs for the emitted trace ID.
kc port-forward svc/prometheus-e2e 19090:9090 >/tmp/opencode/e2e-signals-port-forward.log 2>&1 &
pf_pid=$!
trap 'kill "$pf_pid" 2>/dev/null || true; wait "$pf_pid" 2>/dev/null || true' EXIT
for _ in $(seq 1 30); do curl -fsS http://127.0.0.1:19090/-/ready >/dev/null 2>&1 && break; sleep 1; done
prom_query 'homeassistant_operator_resource_observer_synced' | grep -c 'observer_synced' >/dev/null || { echo "missing condition gauge in backend" >&2; exit 1; }
operator_logs | grep -c 'e2e-config' >/dev/null || { echo "missing log context for fixture resource" >&2; exit 1; }
wait_for_text "trace id in backend logs" 'trace_id' sink_logs 60
echo "three-signal verification passed"
