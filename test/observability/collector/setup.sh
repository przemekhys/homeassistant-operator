#!/usr/bin/env bash
# Create an isolated cluster + operator + Collector fixture. Never run this
# against a shared or production cluster. Teardown is guarded by ownership labels.
set -euo pipefail
# shellcheck source=lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"

require_tools kubectl helm openssl python3
require_context
[ -n "$E2E_IMAGE" ] || { echo "OTEL_E2E_OPERATOR_IMAGE is required" >&2; exit 1; }

if kubectl --context "$E2E_CONTEXT" get namespace "$E2E_NAMESPACE" >/dev/null 2>&1; then
  require_owned_namespace
else
  kubectl --context "$E2E_CONTEXT" create namespace "$E2E_NAMESPACE"
fi
kubectl --context "$E2E_CONTEXT" label namespace "$E2E_NAMESPACE" \
  app.kubernetes.io/managed-by=otel-collector-e2e \
  metrics=enabled \
  pod-security.kubernetes.io/enforce=privileged --overwrite >/dev/null

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

# Short-lived test CA and serving certs bound to the actual Service DNS names.
openssl req -x509 -newkey rsa:2048 -nodes -keyout "$tmp/ca.key" -out "$tmp/ca.crt" \
  -days 2 -subj "/CN=otel-e2e-ca" >/dev/null 2>&1
issue_cert() {
  local name="$1" dns="$2"
  openssl req -newkey rsa:2048 -nodes -keyout "$tmp/$name.key" -out "$tmp/$name.csr" \
    -subj "/CN=$dns" >/dev/null 2>&1
  printf 'subjectAltName=DNS:%s,DNS:%s.%s.svc.cluster.local\nextendedKeyUsage=serverAuth\n' "$dns" "$dns" "$E2E_NAMESPACE" > "$tmp/$name.ext"
  openssl x509 -req -in "$tmp/$name.csr" -CA "$tmp/ca.crt" -CAkey "$tmp/ca.key" -CAcreateserial \
    -out "$tmp/$name.crt" -days 2 -extfile "$tmp/$name.ext" >/dev/null 2>&1
}
issue_cert metrics "homeassistant-operator-metrics-service.$E2E_NAMESPACE.svc"
issue_cert collector "otel-collector-gateway.$E2E_NAMESPACE.svc"

apply_secret() {
  local name="$1"; shift
  kc create secret generic "$name" "$@" --dry-run=client -o yaml | kc apply -f - >/dev/null
}
apply_secret operator-metrics-tls --from-file=tls.crt="$tmp/metrics.crt" --from-file=tls.key="$tmp/metrics.key"
apply_secret operator-metrics-ca --from-file=ca.crt="$tmp/ca.crt"
apply_secret otel-collector-tls --from-file=tls.crt="$tmp/collector.crt" --from-file=tls.key="$tmp/collector.key"
apply_secret otel-collector-ca --from-file=ca.crt="$tmp/ca.crt"
printf 'Bearer otel-e2e-trace-secret-value' > "$tmp/authorization"
apply_secret otel-trace-auth --from-file=authorization="$tmp/authorization"

# Test-only Prometheus remote-write backend and OTLP sink collector.
cat > "$tmp/prometheus.yaml" <<YAML
apiVersion: v1
kind: ConfigMap
metadata: {name: prometheus-e2e, namespace: $E2E_NAMESPACE}
data:
  prometheus.yml: |
    global:
      scrape_interval: 15s
---
apiVersion: apps/v1
kind: Deployment
metadata: {name: prometheus-e2e, namespace: $E2E_NAMESPACE}
spec:
  replicas: 1
  selector: {matchLabels: {app.kubernetes.io/name: prometheus-e2e}}
  template:
    metadata: {labels: {app.kubernetes.io/name: prometheus-e2e}}
    spec:
      containers:
        - name: prometheus
          image: $PROMETHEUS_IMAGE
          args:
            - --config.file=/etc/prometheus/prometheus.yml
            - --web.enable-remote-write-receiver
          ports: [{name: http, containerPort: 9090}]
          volumeMounts: [{name: config, mountPath: /etc/prometheus}]
      volumes: [{name: config, configMap: {name: prometheus-e2e}}]
---
apiVersion: v1
kind: Service
metadata: {name: prometheus-e2e, namespace: $E2E_NAMESPACE}
spec:
  selector: {app.kubernetes.io/name: prometheus-e2e}
  ports: [{name: http, port: 9090, targetPort: http}]
---
apiVersion: v1
kind: ConfigMap
metadata: {name: otel-sink-e2e, namespace: $E2E_NAMESPACE}
data:
  config.yaml: |
    receivers:
      otlp:
        protocols:
          http: {endpoint: 0.0.0.0:4318}
          grpc: {endpoint: 0.0.0.0:4317}
    processors:
      batch: {timeout: 1s}
    exporters:
      debug: {verbosity: detailed}
    service:
      pipelines:
        traces: {receivers: [otlp], processors: [batch], exporters: [debug]}
        logs: {receivers: [otlp], processors: [batch], exporters: [debug]}
---
apiVersion: apps/v1
kind: Deployment
metadata: {name: otel-sink-e2e, namespace: $E2E_NAMESPACE}
spec:
  replicas: 1
  selector: {matchLabels: {app.kubernetes.io/name: otel-sink-e2e}}
  template:
    metadata: {labels: {app.kubernetes.io/name: otel-sink-e2e}}
    spec:
      containers:
        - name: collector
          image: $COLLECTOR_IMAGE
          args: [--config=/etc/otel/config.yaml]
          ports: [{name: otlp-http, containerPort: 4318}, {name: otlp-grpc, containerPort: 4317}]
          volumeMounts: [{name: config, mountPath: /etc/otel}]
      volumes: [{name: config, configMap: {name: otel-sink-e2e}}]
---
apiVersion: v1
kind: Service
metadata: {name: otel-sink-e2e, namespace: $E2E_NAMESPACE}
spec:
  selector: {app.kubernetes.io/name: otel-sink-e2e}
  ports: [{name: otlp-http, port: 4318, targetPort: otlp-http}, {name: otlp-grpc, port: 4317, targetPort: otlp-grpc}]
YAML
kc apply -f "$tmp/prometheus.yaml" >/dev/null

repo="${E2E_IMAGE%:*}"
tag="${E2E_IMAGE##*:}"
helm upgrade --install homeassistant-operator "$ROOT_DIR/charts/homeassistant-operator" \
  --kube-context "$E2E_CONTEXT" --namespace "$E2E_NAMESPACE" \
  --set image.repository="$repo" --set image.tag="$tag" \
  --set replicaCount=3 \
  --set metrics.enabled=true \
  --set metrics.tls.secretName=operator-metrics-tls \
  --set telemetry.traces.enabled=true \
  --set telemetry.traces.protocol=grpc \
  --set "telemetry.traces.endpoint=https://otel-collector-gateway.$E2E_NAMESPACE.svc:4317" \
  --set telemetry.traces.tls.caSecretName=otel-collector-ca \
  --set telemetry.traces.auth.secretName=otel-trace-auth \
  --set telemetry.traces.sampler.ratio=1 \
  --wait --timeout 5m >/dev/null

sed -e "s/observability/$E2E_NAMESPACE/g" \
    -e "s/homeassistant-operator-system/$E2E_NAMESPACE/g" \
    -e "s/otel-collector-read-operator-metrics/otel-e2e-${E2E_NAMESPACE}-read-operator-metrics/g" \
    -e "s#https://metrics-backend.example/api/v1/write#http://prometheus-e2e.$E2E_NAMESPACE.svc:9090/api/v1/write#g" \
    -e "s#https://traces-backend.example#http://otel-sink-e2e.$E2E_NAMESPACE.svc:4318#g" \
    -e "s#https://logs-backend.example#http://otel-sink-e2e.$E2E_NAMESPACE.svc:4318#g" \
    -e "s/insecure: false/insecure: true/g" \
    "$ROOT_DIR/docs/examples/otel-collector/collector.yaml" > "$tmp/collector.yaml"
sed -e "s/observability/$E2E_NAMESPACE/g" \
    -e "s/homeassistant-operator-system/$E2E_NAMESPACE/g" \
    -e "s/otel-collector-read-operator-metrics/otel-e2e-${E2E_NAMESPACE}-read-operator-metrics/g" \
    "$ROOT_DIR/docs/examples/otel-collector/rbac.yaml" > "$tmp/rbac.yaml"
sed -e "s/observability/$E2E_NAMESPACE/g" \
    -e "s/homeassistant-operator-system/$E2E_NAMESPACE/g" \
    "$ROOT_DIR/docs/examples/otel-collector/networkpolicy.yaml" > "$tmp/networkpolicy.yaml"
kc apply -f "$tmp/rbac.yaml" >/dev/null
kc apply -f "$tmp/collector.yaml" >/dev/null
# Keep the production example's NetworkPolicy for static/kubeconform checks,
# but replace its namespaceSelector egress/ingress with an E2E-compatible
# policy. k3d's bundled CNI in this environment rejects the namespaceSelector
# form even for same-namespace traffic; the operator metrics NetworkPolicy
# from the chart remains active and is tested by metrics_security_verify.sh.
kc apply -f "$tmp/networkpolicy.yaml" >/dev/null
kc delete networkpolicy otel-collector-gateway otel-collector-logs --ignore-not-found >/dev/null
cat <<YAML | kc apply -f - >/dev/null
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: otel-e2e-gateway-policy
  namespace: $E2E_NAMESPACE
spec:
  podSelector:
    matchLabels:
      app.kubernetes.io/name: otel-collector-gateway
  policyTypes: [Ingress, Egress]
  ingress:
    - from:
        - ipBlock:
            cidr: 0.0.0.0/0
      ports:
        - port: 4317
          protocol: TCP
        - port: 4318
          protocol: TCP
  # Isolated test namespace: backends and Kubernetes API are internal HTTP/HTTPS.
  egress:
    - {}
---
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: otel-e2e-logs-policy
  namespace: $E2E_NAMESPACE
spec:
  podSelector:
    matchLabels:
      app.kubernetes.io/name: otel-collector-logs
  policyTypes: [Ingress, Egress]
  ingress: []
  egress:
    - {}
YAML
# Re-assert ownership labels after applying the example Namespace object.
kubectl --context "$E2E_CONTEXT" label namespace "$E2E_NAMESPACE" \
  app.kubernetes.io/managed-by=otel-collector-e2e metrics=enabled \
  pod-security.kubernetes.io/enforce=privileged --overwrite >/dev/null
kubectl --context "$E2E_CONTEXT" label clusterrolebinding "otel-e2e-${E2E_NAMESPACE}-read-operator-metrics" \
  app.kubernetes.io/managed-by=otel-collector-e2e --overwrite >/dev/null

kc rollout status deployment/prometheus-e2e --timeout=3m >/dev/null
kc rollout status deployment/otel-sink-e2e --timeout=3m >/dev/null
kc rollout status deployment/otel-collector-gateway --timeout=3m >/dev/null
kc rollout status daemonset/otel-collector-logs --timeout=3m >/dev/null

cat > "$tmp/workload.yaml" <<YAML
apiVersion: v1
kind: Secret
metadata:
  name: e2e-home-bootstrap
  namespace: $E2E_NAMESPACE
type: Opaque
stringData:
  username: e2e-admin
  password: e2e-password-only-for-test
---
apiVersion: ha.homeassistant.io/v1
kind: HomeAssistant
metadata:
  name: e2e-home
  namespace: $E2E_NAMESPACE
spec:
  bootstrap:
    enabled: true
    credentials:
      secretRef:
        name: e2e-home-bootstrap
---
apiVersion: ha.homeassistant.io/v1
kind: HomeAssistantConfiguration
metadata:
  name: e2e-home-config
  namespace: $E2E_NAMESPACE
spec:
  homeAssistantRef:
    name: e2e-home
  configuration: |
    homeassistant:
      name: E2E
---
apiVersion: ha.homeassistant.io/v1
kind: HomeAssistantConfiguration
metadata:
  name: e2e-config
  namespace: $E2E_NAMESPACE
spec:
  homeAssistantRef:
    name: missing-home
  configuration: |
    homeassistant:
      name: E2E
YAML
kc apply -f "$tmp/workload.yaml" >/dev/null


cat > "$tmp/rejected.yaml" <<YAML
apiVersion: ha.homeassistant.io/v1
kind: HomeAssistant
metadata:
  name: e2e-rejected
  namespace: $E2E_NAMESPACE
spec:
  additionalVolumes:
    volumes:
      - name: config
        emptyDir: {}
YAML
if kc apply --dry-run=server -f "$tmp/rejected.yaml" >/dev/null 2>&1; then
  echo "expected the validating webhook to reject the reserved volume name" >&2
  exit 1
fi

echo "E2E fixture ready in namespace $E2E_NAMESPACE"
