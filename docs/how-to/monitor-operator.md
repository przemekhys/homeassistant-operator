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

The Collector's `prometheus` receiver can scrape the same endpoint. The receiver
supports bearer-token files and TLS:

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
and mount the CA Secret into the Collector pod.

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
5. Check `up` and the scrape error in Prometheus before assuming a metric is
   missing from the operator.

The full metric list and PromQL examples are in the
[Metrics reference](../reference/metrics.md). The operational questions that
each signal answers are in the
[operational questions reference](../reference/operational-questions.md).
