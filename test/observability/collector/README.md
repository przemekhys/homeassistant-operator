# Collector end-to-end validation

This directory is an opt-in validation harness for the operator's optional
metrics, logs and traces path. It is **not** a unit test and is not run by
`make test`. It creates a dedicated namespace, opens a local port-forward,
starts a pinned Prometheus remote-write receiver and a pinned Collector sink,
and can only delete the namespace it created (guarded by the
`app.kubernetes.io/managed-by=otel-collector-e2e` label).

Never point this harness at a shared or production cluster. Use an isolated
test context and a new namespace, with a locally available or registry-pinned
operator image. Required tools: `kubectl`, `helm`, `openssl`, `curl`,
`python3`, and the pinned collector/prometheus/curl images named in `setup.sh`.

## Run

```sh
export OTEL_E2E_CONTEXT="<isolated-kube-context>"
export OTEL_E2E_NAMESPACE="<new-dedicated-namespace>"
export OTEL_E2E_OPERATOR_IMAGE="<operator-image:tag>"
./test/observability/collector/setup.sh
./test/observability/collector/verify.sh
./test/observability/collector/teardown.sh
```

`setup.sh` verifies the namespace ownership before creating resources, installs
three operator replicas with opt-in traces and existing metrics over HTTPS/auth,
generates short-lived test CA/uploaded cert Secrets, deploys the example
Collector plus test backends, and triggers satisfied and rejected webhook
admission requests plus a reconcile with an unreachable Home Assistant. The log
agent runs in the dedicated E2E namespace with privileged Pod Security only for
`/var/log/pods` access; the operator pod keeps its Restricted security context.

`verify.sh` runs the independent scripts:

- `config_test.sh` — statically validates the complete example manifests and
  pipelines; uses the pinned Collector's `validate` command when installed.
- `metrics_verify.sh` — verifies per-replica scrape through Collector,
  existing metric families/labels, no parallel reconcile counter family and
  condition telemetry present in the backend.
- `metrics_security_verify.sh` — verifies HTTPS, CA validation, token
  authentication/authorization and NetworkPolicy denial from an unlabeled
  namespace.
- `signals_verify.sh` — verifies metrics, logs, traces, HA/Kubernetes child
  spans, separate accepted/denied webhook spans and trace/log correlation.
- `failure_verify.sh` — verifies three replicas, leader lease, independence from
  unavailable Collector and backend, bounded/rate-limited export diagnostics,
  restart and leader transition.
- `privacy_verify.sh` — searches collected logs/span output for test secret
  markers and forbidden payload fields.

The harness intentionally uses a console `debug` sink for logs/traces so it can
run without a specific commercial or multi-component backend. The production-like
three-signal example with backend endpoints, RBAC and NetworkPolicy is in
[`docs/examples/otel-collector/README.md`](../../../docs/examples/otel-collector/README.md).
In an environment with no cluster, report these E2E checks as not run; do not
present the unit/contract tests as a substitute for a real Collector/backend.
