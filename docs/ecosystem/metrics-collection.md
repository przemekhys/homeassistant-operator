# Collect operator metrics

*Ecosystem guide — scrape operator metrics with Prometheus or OpenTelemetry Collector.*

Prometheus, Prometheus Operator, OpenTelemetry Collector and Grafana are
third-party tools. Adapt these examples to your installed versions and
configuration; the collection examples have not been independently revalidated
against specific tool versions during this documentation move. First
[enable the operator's metrics endpoint](../how-to/monitor-operator.md)
and allow access from the collector.

## Scrape with Prometheus

Bind the Prometheus ServiceAccount to the metrics reader ClusterRole rendered
by the chart. Adjust the release name, ServiceAccount and namespace:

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

Save this as `prometheus-metrics-rbac.yaml` and apply it:

```sh
kubectl apply -f prometheus-metrics-rbac.yaml
```

Add a scrape job to Prometheus and mount the CA that signed the serving
certificate:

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

For the default self-signed development certificate, replacing `ca_file` with
`insecure_skip_verify: true` disables certificate verification. Do not use this
shortcut for production.

## Use a Prometheus Operator ServiceMonitor

The optional `metrics.serviceMonitor.enabled=true` renders a `ServiceMonitor`.
The base installation does not require Prometheus Operator CRDs. From a project
checkout, for example:

```sh
CHART=./charts/homeassistant-operator
NAMESPACE=homeassistant-operator-system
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
`tls.crt` and `tls.key`, and `operator-metrics-ca` with the signing CA under
`metrics.serviceMonitor.caKey` (default `ca.crt`). Alternatively, use
`metrics.certManager.enabled=true` and omit `metrics.tls.secretName`; the CA
Secret must still match the issued certificate. Adjust the labels to match your
Prometheus selector.

The endpoint uses `bearerTokenFile`, defaulting to the mounted ServiceAccount
token. The ServiceMonitor's `SafeAuthorization` does not accept
`credentialsFile`; for a token in a Secret, use `authorization.credentials`
with a Secret selector. Keep `metrics.serviceMonitor.insecureSkipVerify=false`
in production.

## Use an OpenTelemetry Collector

The Collector's `prometheus` receiver can scrape the endpoint using a bearer
token and TLS:

```yaml
receivers:
  prometheus/operator:
    config:
      scrape_configs:
        - job_name: homeassistant-operator
          scheme: https
          metrics_path: /metrics
          bearer_token_file: /var/run/secrets/kubernetes.io/serviceaccount/token
          tls_config:
            ca_file: /etc/otel/operator-metrics-ca/ca.crt
            server_name: homeassistant-operator-metrics-service.homeassistant-operator-system.svc
          static_configs:
            - targets:
                - homeassistant-operator-metrics-service.homeassistant-operator-system.svc:8443
```

Run the Collector with a ServiceAccount bound to the metrics reader ClusterRole,
mount the signing CA and add the receiver to your metrics pipeline.

## Install example alerts and dashboard

The project checkout contains `config/observability/alerts.yaml`,
`config/observability/alerts_test.yaml` and `config/observability/dashboard.json`.
Confirm Prometheus can scrape the endpoint, then validate the portable rules:

```sh
promtool check rules config/observability/alerts.yaml
promtool test rules config/observability/alerts_test.yaml
```

For Prometheus Operator, wrap the rules' `groups:` in a `PrometheusRule`'s
`spec`, use labels selected by your Prometheus, and apply it in the monitoring
namespace. Do not replace an existing rule object unintentionally.

For standalone Prometheus, copy or mount the rules under a new filename, add
that path to `rule_files` without removing existing entries, validate the
configuration with `promtool check config`, and reload Prometheus. HTTP reload
requires `--web.enable-lifecycle`; otherwise use your deployment's normal
reload or restart procedure. Confirm the rules appear in Prometheus.

Import `config/observability/dashboard.json` into Grafana and select the
Prometheus datasource. The dashboard's `kind` and `namespace` filters query the
condition gauge. The rules and dashboard require neither log parsing nor a
CRD-specific kube-state-metrics configuration.

The default 10-minute alert windows and 30-minute informational reconciling
window are starting points, not SLOs; tune them for your cluster. Queries use
`max by` for problems and `min by` for a healthy view across replicas. Missing
telemetry is not evidence of health. See the [operational questions reference](../reference/operational-questions.md#persistence-thresholds-and-what-is-not-an-slo).
