# OpenTelemetry Collector example

*Example — a complete, separately deployed Collector for the operator's metrics, logs and traces.*

The operator's Helm chart never installs this Collector. Install it only when
you want telemetry delivered to a backend. Nothing here is required for the
operator to reconcile or pass readiness. Replace the example namespaces,
release name, backend endpoints and image tag with values verified in your
environment before applying.

## What is collected

- **Metrics:** the gateway Collector scrapes each operator pod through Kubernetes
  endpoint discovery over HTTPS `/metrics`, keeps `honor_labels: true`, and
  writes the existing Prometheus/OpenMetrics families to a remote-write backend.
  The operator keeps its existing metrics endpoint and does not emit a parallel
  OTLP metrics stream.
- **Traces:** the operator exports optional OTLP traces over TLS to the gateway
  Service (`otel-collector-gateway.observability.svc:4317` or `:4318`). The
  gateway forwards them to the configured traces backend.
- **Logs:** the per-node log agent reads only the operator manager container's
  stdout files from `/var/log/pods` and forwards them to the logs backend. Logs
  are not exported directly by the operator process. Filelog offsets are kept in
  a hostPath directory; lost or duplicate lines are still possible after a node
  or storage failure.

The Home Assistant instance itself is not instrumented. No resource names, UIDs,
URLs, CR bodies, tokens, backup recovery keys, Secret contents or complete HA
responses are exported as tracing or metric attributes.

Validation note: this example and its ConfigMaps were validated in the pinned
Collector image, and the three-signal path was exercised end-to-end in an
isolated k3d cluster (see `test/observability/collector/`). Some CNIs, including
the bundled k3d CNI used by the harness, enforce `namespaceSelector` ingress
differently; keep this policy where your CNI supports it or adapt it to your
cluster's CNI, and verify with an untrusted namespace.

## Prerequisites

1. Install the operator with metrics enabled and a trusted serving certificate
   (or cert-manager), and make sure `metrics.networkPolicy.enabled=true`. The
   namespace running the Collector must carry the `metrics: enabled` label; this
   example does so on `observability`.
2. Create the metrics CA Secret expected by the gateway before applying the
   example, for example `operator-metrics-ca` with `ca.crt` matching the
   operator metrics serving certificate. The gateway mounts it read-only at
   `/etc/otel/operator-metrics-ca`. The certificate must be valid for the
   configured `server_name` (`homeassistant-operator-metrics-service.<namespace>.svc`).
3. Create `otel-collector-tls` in `observability` with `tls.crt` and `tls.key`
   whose certificate covers `otel-collector-gateway.observability.svc`. The
   operator's Client CA Secret (`otel-collector-ca` in the operator namespace)
   must contain that issuing CA under `ca.crt`.
4. Create the optional authorization header Secret if you enable it on the
   operator chart: key `authorization` contains the complete header value, for
   example `Bearer <token>`. The operator mounts it read-only and never renders
   its value in manifests or logs. The example receiver uses TLS and a
   NetworkPolicy ingress boundary; configure your gateway/authentication extension
   if it must verify that bearer value before forwarding.
5. The log-agent DaemonSet requires a dedicated namespace that allows node
   `hostPath` read access to `/var/log/pods`. This is intentionally outside the
   operator's Restricted Pod Security namespace. Prefer an existing trusted node
   log agent if your cluster does not permit this exception; the important part
   is collecting the operator manager container's stdout with the same labels.

## Apply

Adjust the namespaces/endpoints in the manifests, then:

```sh
kubectl apply -f docs/examples/otel-collector/rbac.yaml
kubectl apply -f docs/examples/otel-collector/collector.yaml
kubectl apply -f docs/examples/otel-collector/networkpolicy.yaml
```

Enable opt-in traces on the operator chart:

```sh
CHART=./charts/homeassistant-operator
NAMESPACE=homeassistant-operator-system
helm upgrade --install homeassistant-operator "$CHART" \
  --namespace "$NAMESPACE" \
  --set metrics.enabled=true \
  --set telemetry.traces.enabled=true \
  --set telemetry.traces.protocol=grpc \
  --set telemetry.traces.endpoint="https://otel-collector-gateway.observability.svc:4317" \
  --set telemetry.traces.tls.caSecretName=otel-collector-ca \
  --set telemetry.traces.auth.secretName=otel-trace-auth \
  --set telemetry.traces.sampler.ratio=0.1
```

Logs are enabled in the Collector example independently of the trace opt-in;
the operator always writes its existing stdout logs. Metrics remain opt-in
through `metrics.enabled=true`.

## Correlation and verifying telemetry

The alert `HomeAssistantOperatorTelemetryUnavailable` fires on missing operator
condition data. To distinguish missing data from a healthy instance, open the
target page in the metrics backend and check the scrape `up` series for every
operator replica, then inspect the gateway's own `/health` and its memory/queue
limits. A missing trace is normal when sampling drops it; a missing log or
metric from the Collector is an observability-pipeline failure, not proof that
the operator is healthy or failed.

For a trace that reached the backend, search by `trace_id` in the logs
(operator structured logs include `trace_id` and `span_id`). Long-running work
is linked by its durable `operation_id` in status/logs across reconcile and
restart; a single trace ID is not a durable operation identifier. To narrow an
alert to a resource, use its `kind`, `namespace`, and `name` from the condition
gauge and then read `status.conditions` and logs; a sampled trace can then show
the HA/Kubernetes operations that took time. Aggregated counters do not carry
resource identity and must not be used as labels for it.

See the full signal and privacy contract in
[`docs/reference/telemetry.md`](../../reference/telemetry.md).
