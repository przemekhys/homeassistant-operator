# Monitor the operator

*How-to — enable and check the operator's metrics endpoint.*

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

See [scrape with Prometheus](../ecosystem/metrics-collection.md#scrape-with-prometheus).

## Use the Prometheus Operator ServiceMonitor

See [use a Prometheus Operator ServiceMonitor](../ecosystem/metrics-collection.md#use-a-prometheus-operator-servicemonitor).

## Use an OpenTelemetry Collector

See [use an OpenTelemetry Collector](../ecosystem/metrics-collection.md#use-an-opentelemetry-collector).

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

## Install alerts and the dashboard

Example alerts in `config/observability/alerts.yaml` and the dashboard in
`config/observability/dashboard.json` suggest signals to monitor, including
resource readiness and missing telemetry. Adapt the thresholds to your needs;
they are not SLOs. See the [metrics collection guide](../ecosystem/metrics-collection.md#install-example-alerts-and-dashboard)
for use with Prometheus and Grafana.

The full metric list and PromQL examples are in the
[Metrics reference](../reference/metrics.md). The operational questions that
each signal answers are in the
[operational questions reference](../reference/operational-questions.md).
