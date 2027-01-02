#!/usr/bin/env bash
# Validate the example manifests and, when available, the pinned Collector image.
set -euo pipefail
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
require() { command -v "$1" >/dev/null 2>&1 || { echo "missing $1" >&2; exit 1; }; }
require python3
python3 - "$ROOT_DIR/docs/examples/otel-collector" <<'PY'
import pathlib, sys, yaml
root = pathlib.Path(sys.argv[1])
for name in ('collector.yaml', 'rbac.yaml', 'networkpolicy.yaml'):
    docs = list(yaml.safe_load_all((root / name).read_text()))
    if not docs:
        raise SystemExit(f'{name}: no documents')
configs = [d for d in yaml.safe_load_all((root / 'collector.yaml').read_text())
           if d and d.get('kind') == 'ConfigMap']
raw = '\n'.join(d['data']['config.yaml'] for d in configs)
if 'prometheus/operator:' not in raw or 'filelog/operator:' not in raw or 'otlp/traces:' not in raw:
    raise SystemExit('collector.yaml must define metrics, logs and traces pipelines')
if 'honor_labels: true' not in raw:
    raise SystemExit('prometheus receiver must preserve existing labels')
if 'otel/opentelemetry-collector-contrib:0.128.0' not in (root / 'collector.yaml').read_text():
    raise SystemExit('collector image must be pinned')
print('static collector example contract ok')
PY
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
python3 - "$ROOT_DIR/docs/examples/otel-collector/collector.yaml" "$tmp" <<'PY'
import pathlib, sys, yaml
root = pathlib.Path(sys.argv[1]); out = pathlib.Path(sys.argv[2])
for i, doc in enumerate(yaml.safe_load_all(root.read_text())):
    if doc and doc.get('kind') == 'ConfigMap':
        (out / f'config-{i}.yaml').write_text(doc['data']['config.yaml'])
PY
image="otel/opentelemetry-collector-contrib:0.128.0"
if command -v docker >/dev/null 2>&1 && docker info >/dev/null 2>&1; then
  mkdir -p "$tmp/storage" "$tmp/tls" "$tmp/ca" "$tmp/sa"
  touch "$tmp/sa/token" "$tmp/ca/ca.crt" "$tmp/tls/tls.crt" "$tmp/tls/tls.key"
  for f in "$tmp"/config-*.yaml; do
    docker run --rm \
      -e METRICS_REMOTE_WRITE_ENDPOINT=https://metrics.example.test/api/v1/write \
      -e TRACES_OTLP_ENDPOINT=https://traces.example.test \
      -e LOGS_OTLP_ENDPOINT=https://logs.example.test \
      -e OPERATOR_NAMESPACE=homeassistant-operator-system \
      -v "$f:/etc/otelcol/config.yaml:ro" \
      -v "$tmp/storage:/var/lib/otelcol/file_storage" \
      -v "$tmp/tls:/etc/otel/tls:ro" \
      -v "$tmp/ca:/etc/otel/operator-metrics-ca:ro" \
      -v "$tmp/sa/token:/var/run/secrets/kubernetes.io/serviceaccount/token:ro" \
      "$image" validate --config=/etc/otelcol/config.yaml >/dev/null
  done
  echo "pinned Collector image accepted both configs"
elif command -v otelcol-contrib >/dev/null 2>&1; then
  for f in "$tmp"/config-*.yaml; do
    otelcol-contrib validate --config="$f" >/dev/null
  done
else
  echo "Collector binary/container tool unavailable; static config validation only"
fi
