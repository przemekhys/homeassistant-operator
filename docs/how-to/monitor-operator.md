# Monitor the operator

*How-to — expose the operator's metrics and scrape them with Prometheus or an OpenTelemetry Collector.*

The operator exposes Prometheus/OpenMetrics data on `/metrics`. The chart keeps
metrics disabled by default. When enabled, the endpoint is HTTPS and requires
Kubernetes authentication and authorization unless you explicitly disable
`metrics.secure`.

## Enable the endpoint

Set `metrics.enabled=true`. The defaults serve HTTPS on port `8443`, render a
`ClusterIP` Service and require authentication:

```sh
CHART=./charts/homeassistant-operator
NAMESPACE=homeassistant-operator-system
helm upgrade --install homeassistant-operator \
  "$CHART" \
  --namespace "$NAMESPACE" \
  --set metrics.enabled=true \
  --set metrics.secure=true
```

The metrics values and flags in this guide are part of the current chart in this
repository. Until they are in a published chart release, the examples install
the local chart. After the release, replace `$CHART` with
`oci://ghcr.io/przemekhys/charts/homeassistant-operator` and pass `--version`.

For a production certificate, provide an existing Secret with `tls.crt` and
`tls.key`:

```sh
helm upgrade --install homeassistant-operator \
  "$CHART" \
  --namespace "$NAMESPACE" \
  --set metrics.enabled=true \
  --set metrics.tls.secretName=operator-metrics-tls
```

Alternatively, set `metrics.certManager.enabled=true` to issue the serving
certificate with cert-manager. `metrics.tls.secretName` takes precedence when
both are set.

A plaintext endpoint is for a trusted local network only:

```sh
helm upgrade --install homeassistant-operator \
  "$CHART" \
  --namespace "$NAMESPACE" \
  --set metrics.enabled=true \
  --set metrics.secure=false
```

## Check the Service

```sh
kubectl get service -n "$NAMESPACE" -l control-plane=controller-manager
kubectl get endpoints -n "$NAMESPACE" -l control-plane=controller-manager
```

The Service port name and scheme follow `metrics.secure`: `https` or `http`.
Custom annotations passed as `metrics.service.annotations` are rendered
unchanged. The chart deliberately adds no `prometheus.io/*` annotations, because
their meaning depends on the collector configuration; add them yourself only if
your collector reads them.

## Scrape with a port-forward

For a quick check from a workstation:

```sh
kubectl port-forward -n "$NAMESPACE" service/homeassistant-operator-metrics-service 8443:8443
```

The default in-memory certificate is self-signed and the endpoint requires a
token, so use the ServiceAccount token and skip verification only for this
development check:

```sh
kubectl create serviceaccount metrics-scraper -n "$NAMESPACE"
kubectl create clusterrolebinding metrics-scraper-read \
  --clusterrole=homeassistant-operator-metrics-reader \
  --serviceaccount="$NAMESPACE:metrics-scraper"
TOKEN=$(kubectl create token metrics-scraper -n "$NAMESPACE")
curl --insecure \
  -H "Authorization: Bearer $TOKEN" \
  https://127.0.0.1:8443/metrics
```

The reader role is named after the release; adjust
`homeassistant-operator-metrics-reader` if you installed under a different
release name. Create the binding before requesting the token so the first
request is authorized. Skip the `create` commands if the objects already exist.

An empty or unchanged output is not proof that the endpoint is healthy; check
the HTTP status and the `homeassistant_operator_resource_observer_synced` series.

## Scrape Prometheus without the Prometheus Operator

Create a ClusterRoleBinding so the Prometheus ServiceAccount can read the
non-resource URL. The chart already renders the reader ClusterRole when metrics
are enabled; bind it to the scraper's ServiceAccount:

```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: prometheus-read-operator-metrics
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: homeassistant-operator-metrics-reader
subjects:
  - kind: ServiceAccount
    name: prometheus
    namespace: monitoring
```

```sh
kubectl apply -f prometheus-metrics-rbac.yaml
```

Add a scrape job to the Prometheus configuration. Mount the CA that signed the
serving certificate so verification stays on:

```yaml
scrape_configs:
  - job_name: homeassistant-operator
    scheme: https
    metrics_path: /metrics
    bearer_token_file: /var/run/secrets/kubernetes.io/serviceaccount/token
    tls_config:
      ca_file: /etc/prometheus/operator-metrics-ca/ca.crt
      server_name: homeassistant-operator-metrics-service.homeassistant-operator-system.svc
    static_configs:
      - targets:
          - homeassistant-operator-metrics-service.homeassistant-operator-system.svc:8443
```

For the default self-signed development certificate, replace `ca_file` with
`insecure_skip_verify: true` and accept the trade-off explicitly.

## Use the Prometheus Operator ServiceMonitor

`metrics.serviceMonitor.enabled=true` renders a `ServiceMonitor`. It is optional:
the base installation does not require Prometheus Operator CRDs.

```sh
helm upgrade --install homeassistant-operator \
  "$CHART" \
  --namespace "$NAMESPACE" \
  --set metrics.enabled=true \
  --set metrics.serviceMonitor.enabled=true \
  --set metrics.tls.secretName=operator-metrics-tls \
  --set metrics.serviceMonitor.caSecretName=operator-metrics-ca \
  --set-string metrics.serviceMonitor.labels.release=kube-prometheus-stack
```

Both Secrets must exist in the release namespace: `operator-metrics-tls` with
`tls.crt` and `tls.key`, and `operator-metrics-ca` with the CA that signed that
certificate under the configured `metrics.serviceMonitor.caKey` (default
`ca.crt`). Do not point `caSecretName` at an unrelated CA, or the scrape fails
verification. Alternatively, set `metrics.certManager.enabled=true` and leave
`metrics.tls.secretName` empty; cert-manager issues the serving certificate and
`caSecretName` must select the CA that signed it.

The endpoint uses the supported file-based `bearerTokenFile` field, pointing at
the mounted ServiceAccount token by default. Prometheus Operator's
`ServiceMonitor` endpoint uses `SafeAuthorization`, which does not accept
`credentialsFile`; if the token is stored in a Secret, use
`authorization.credentials` with a Secret selector instead. When
`metrics.serviceMonitor.caSecretName` is set, the rendered `tlsConfig.ca.secret`
selects that Secret and key (`metrics.serviceMonitor.caKey`, default `ca.crt`).
Keep `metrics.serviceMonitor.insecureSkipVerify=false` in production.

## Use an OpenTelemetry Collector

Metrics, traces and logs are independent delivery paths; the chart does not
install a Collector. The complete three-signal example with pinned images,
TLS/CA, Secret mounts, per-replica discovery, RBAC and NetworkPolicy lives in
[docs/examples/otel-collector - three-signal example](../examples/otel-collector/README.md).

For metrics, the Collector's `prometheus` receiver scrapes every operator
endpoint over HTTPS with the metrics reader ServiceAccount, CA verification and
`honor_labels: true` so existing names, labels, histogram semantics, alerts and
dashboard queries remain valid. The operator does **not** emit a second OTLP
metrics stream, so do not send the same operator measurement to the same backend
by both direct scrape and a new OTLP metrics path. The receiver must discover
each replica (not a load-balanced static Service target), and multiple Collector
replicas must not scrape the same targets simultaneously without sharding.

The example also deploys a per-node log agent reading only the operator manager
container's stdout files from `/var/log/pods` and forwarding to a logs backend.
This log agent needs a dedicated monitoring namespace with node log-host access;
do not install it into the operator's Restricted namespace.

### Enable optional traces

Traces are off by default. Enable them with an explicit endpoint, protocol and
optional Secret references (values are never placed in manifest fields):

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

The endpoint must be HTTPS unless `telemetry.traces.insecure=true` is chosen as
an explicit controlled-test opt-in. For `http/protobuf`, include the trace path
such as `/v1/traces`. `telemetry.traces.auth.secretName` mounts an existing
Secret read-only; its configured key contains the complete `Authorization`
header value, never a chart value. Queue/batch limits, export timeout and
shutdown timeout are configurable under `telemetry.traces` (defaults and exact
supported settings are in the [telemetry reference](../reference/telemetry.md)).

Kept logs contain `trace_id` and `span_id` when a log occurs in an active span;
logs are collected from stdout rather than exported directly over OTLP. Never
rely on a trace ID as the only correlation for work crossing multiple
reconciles or restarts — use the durable `operation_id` described in the
telemetry reference.

## Restrict ingress with a NetworkPolicy

The chart renders a NetworkPolicy when `metrics.enabled=true` and
`metrics.networkPolicy.enabled=true` (the default). It allows the metrics port
only from namespaces labelled `metrics: enabled`. Label the monitoring
namespace:

```sh
kubectl label namespace monitoring metrics=enabled
```

Webhook ingress is a separate rule and stays available when the webhook is
enabled. Egress is not restricted.

## Diagnose missing data

1. Confirm the endpoint answers and the token is accepted:

   ```sh
   curl --insecure -o /dev/null -w '%{http_code}\n' \
     -H "Authorization: Bearer $TOKEN" \
     https://127.0.0.1:8443/metrics
   ```

2. Confirm the Prometheus target is up and the scrape is not rejected by RBAC.
3. Check `homeassistant_operator_resource_observer_synced`. `0` means the
   condition snapshot is incomplete and readiness, counts and condition series
   are withheld; it is not a sign that everything is healthy.
4. Confirm the NetworkPolicy label on the scraper namespace and that the scraper
   can reach the Service port.
5. Check `up` and the scrape error in Prometheus or the Collector's per-target
   status before assuming a metric is missing from the operator.
6. If traces or logs are missing while metrics work, check the Collector
   receiver/exporter queue metrics, Secret mounts and CA/TLS errors, and the
   Collector's own health endpoint. The operator's export failure is rate-limited
   in logs (`telemetry_export_failed`) and must not change readiness or block
   reconcile/webhook traffic.
7. Remember that missing data, a sampled-out trace, or a dropped scrape is never
   evidence of a healthy instance. Use `status.conditions`, logs and the exact
   [`telemetry reference`](../reference/telemetry.md) signal rules to decide what
   is actually known.

The full metric list and PromQL examples are in the
[Metrics reference](../reference/metrics.md). What traces cover, what is out of
scope, retention/privacy and telemetry-failure diagnosis are in the
[telemetry reference](../reference/telemetry.md). The operational questions that
each signal answers are in the
[operational questions reference](../reference/operational-questions.md).
