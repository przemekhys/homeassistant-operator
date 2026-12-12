# Operator observability

Apply this guidance to changes in controllers, the HA client, and production paths, as well as diagnostics, metrics, and alerts. Adapt instrumentation to Kubernetes' asynchronous model and existing project mechanisms. Do not require a new tracing stack, request ID, or additional dependencies without justification.

## Establish the current state

1. Check the current checkout, controller registration, instrumentation, tests, and documentation. Metrics and names may differ across branches; do not treat examples or uncommitted changes as guarantees for other versions.
2. If present, read `docs/reference/metrics.md`, `docs/reference/operational-questions.md`, `docs/how-to/monitor-operator.md`, and relevant `config/observability/` files. Verify claims against code and tests. Identify missing signals as gaps, not working features.
3. Write 2–4 operational questions for the change, such as whether a resource becomes ready, reconciliation is stuck, or HA calls fail and why. Map each to an existing or proposed signal, accounting for limitations and cost.

## Choosing signals

- **Status and conditions** describe an individual resource. Distinguish waiting, degradation, and failure; check generation and existing condition semantics. Successful reconciliation or a requeue does not prove readiness.
- **Metrics** support aggregation and trends. Reuse existing controller-runtime and project metrics instead of duplicating them blindly. For dependencies analyze call volume, errors, and latency; for queues also consider waiting and saturation. Histograms support percentiles; check exactly what time interval is measured.
- Treat metric names, types, labels, and semantics as a potential compatibility contract: check documentation and query impact before changes. Labels should have bounded value sets; do not add resource names, namespaces, URLs, identifiers, error text, or other unbounded data without explicitly analyzing cost and the existing contract.
- **Logs and Kubernetes events** explain specific cases. Use the existing structured logger and controller/resource context where useful; limit repeated messages in the reconcile loop. Do not log tokens, secrets, request bodies, or sensitive data; errors and status messages may also contain them.
- Consider **tracing** when it actually answers a question about boundaries or latency. Propagate existing context if supported; do not promise unverified end-to-end traces.
- Missing series, an unavailable endpoint, or an empty dashboard means missing data, not health. Account for restarts, multiple replicas, leader election, and series lifetime before interpreting or aggregating metrics.

## Integration and verification

- Do not assume Prometheus, ServiceMonitor, Grafana, or cert-manager is installed. Check chart options, required CRDs, selectors, TLS, authentication, RBAC, and network policies. Do not weaken security or install dependencies by default.
- Alerts should identify actionable, significant symptoms, with justified thresholds and durations and diagnostic guidance or a runbook. Distinguish missing telemetry from absence of failure. Dashboards and queries must match actual metrics and labels.
- Test relevant success, error, waiting, and cancellation paths, label bounds, secret leakage, and counter/histogram semantics. Where relevant, check resource deletion, restart, and multiple replicas. For chart changes, check rendering and variants without optional CRDs.
- Verify actual export, queries, and alerts in the available environment; explicitly report what could not be checked when environments or dependencies are missing. Update the metrics reference, question map, monitoring instructions, and alert/dashboard artifacts when they exist and are affected.
