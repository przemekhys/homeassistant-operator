# Telemetry

*Reference — what the operator traces and correlates, what is intentionally out of scope, and how to configure and diagnose telemetry.*

The operator has three observability paths with separate delivery:

| Signal | Produced by operator | Collected by | Backend contract |
|--------|----------------------|--------------|------------------|
| Metrics | existing Prometheus/OpenMetrics `/metrics` endpoint | Prometheus or an OpenTelemetry Collector `prometheus` receiver | existing names, labels, types and histogram semantics in [Metrics](metrics.md) |
| Logs | existing structured zap logging to stdout | Collector `filelog` receiver reading container stdout | stable event, controller context, `trace_id`/`span_id` while a span is active |
| Traces | optional OTLP traces over gRPC or HTTP/protobuf | Collector OTLP receiver | bounded spans for reconcile, HA, Kubernetes, webhooks and long-running stages |

The chart does not install a Collector and no operator feature requires one.
Home Assistant itself is not instrumented. There is no native OTLP metrics
exporter and no direct OTLP log bridge from the Go process.

## Traces configuration

Tracing is opt-in per Helm release under `telemetry.traces`. Defaults keep it
disabled and create no exporter or network connection. The complete chart
settings are documented in the [Helm values reference](helm-values.md); the
supported operator settings are:

| Chart value | Environment passed to operator | Meaning / default |
|-------------|--------------------------------|-------------------|
| `telemetry.traces.enabled` | `TELEMETRY_TRACES_ENABLED` | `false`; off has no exporter and no collector dependency |
| `telemetry.traces.protocol` | `TELEMETRY_TRACES_PROTOCOL` | `grpc` (default) or `http/protobuf`; for HTTP the endpoint includes `/v1/traces` |
| `telemetry.traces.endpoint` | `TELEMETRY_TRACES_ENDPOINT` | HTTPS endpoint/host without credentials in the URL; required when enabled |
| `telemetry.traces.insecure` | `TELEMETRY_TRACES_INSECURE` | `false`; plaintext is only an explicit controlled-test opt-in |
| `telemetry.traces.tls.caSecretName` / `caSecretKey` | `TELEMETRY_TRACES_TLS_CA_FILE` | optional existing Secret/key mounted read-only for CA verification |
| `telemetry.traces.auth.secretName` / `secretKey` | `TELEMETRY_TRACES_AUTH_HEADER_FILE` | optional existing Secret/key containing the complete `Authorization` header value |
| `telemetry.traces.sampler.ratio` | `TELEMETRY_TRACES_SAMPLER_RATIO` | parent-based trace-ID ratio `0..1`, default `0.1` |
| `telemetry.traces.batch.maxQueueSize` | `TELEMETRY_TRACES_MAX_QUEUE_SIZE` | bounded span queue, default `2048`, maximum `100000` |
| `telemetry.traces.batch.maxExportBatchSize` | `TELEMETRY_TRACES_MAX_EXPORT_BATCH_SIZE` | batch limit, default `512`, must not exceed queue |
| `telemetry.traces.batch.scheduleDelay` | `TELEMETRY_TRACES_BATCH_TIMEOUT` | queued batch delay, default `5s` |
| `telemetry.traces.exportTimeout` | `TELEMETRY_TRACES_EXPORT_TIMEOUT` | per-export attempt timeout, default `5s`, maximum `2m` |
| `telemetry.traces.shutdownTimeout` | `TELEMETRY_TRACES_SHUTDOWN_TIMEOUT` | fresh-context flush limit at shutdown, default `5s`, maximum `1m` |

The chart validates protocol, scheme/TLS requirement, URL credentials/query,
sampler bounds, queue/batch limits and duration shape at render time. The
operator validates the same bounds at startup. A missing Secret file or invalid
CA prevents startup with a diagnostic that never includes secret contents.

Only the settings above are an operator configuration contract. Arbitrary
`OTEL_*` environment variables are not documented or promised; do not rely on
them to configure endpoint, credentials, sampler or queues. The operator passes
explicit endpoint, headers, TLS and sampling options to the selected SDK
exporters and does not enable automatic HTTP client instrumentation.

## What a trace contains

Each controller reconcile starts a new independent root span named `reconcile`.
It is never a child of the previous reconcile, a queued object, or an unrelated
caller. Safe attributes on the root are:

- `controller`: reconciler name from the existing closed controller domain;
- `resource.kind`: managed Kubernetes kind;
- `stage`: bounded stage name, updated while work progresses;
- `result`: `success`, `waiting` or `error`;
- `reason`: `none`, `requeue`, `canceled`, `timeout`, `error` or another
  bounded classification. Cancellation is not reported as a real failure;
  waiting/requeue is not an error.

Child spans are created only for operations that answer "what are we waiting
for?" or cross a meaningful boundary:

- `kubernetes.api` for actual Kubernetes API requests (cache reads do not make
  API requests and are not pretended to have one), with bounded HTTP verb class;
- `ha.rest` for Home Assistant REST calls, with the existing closed `operation`
  label domain;
- `ha.websocket` for HTTPS WebSocket connect/auth and commands, with bounded
  `operation`; no message payload or token is attached;
- `bootstrap`, `backup`, `repository.fetch`, `repository.release`,
  `configuration.update`, `configuration.hot_reload`, and
  `configuration.checksum` for the significant lifecycle stages;
- `webhook.admission` for incoming admission requests, with bounded webhook
  name, operation, and `result` `accepted` or `denied`.

Spans never attach resource names, namespaces, UIDs, URLs, full HA responses,
CR bodies, headers, tokens, recovery keys or raw error text. Errors are reduced
to closed classifications; `RecordError` is not used with arbitrary error
values. This applies to the operator's own spans; the existing log policy for
safe structured fields remains separate.

Tracing context is local to the operator's call chain. Incoming raw HTTP
`traceparent` headers are not unpacked into a trusted parent by manual
instrumentation; automatic HTTP propagation is not enabled. Outgoing calls to
Home Assistant, Kubernetes, repository hosts and other external services do not
receive `traceparent`, `tracestate` or baggage headers. A trace therefore stays
in the operator process and may end at the Collector's OTLP receiver.

## Sampling, retention and resource data

Sampling is head-based and parent-based on an explicit ratio. A missing trace
cannot distinguish "not sampled/lost" from "no work happened". Always use logs,
status and metrics for work that must be explained; traces are diagnostic
detail. Export is asynchronous and bounded: when the queue is full, spans are
dropped so reconcile and admission never wait for the Collector. Exported
attributes are limited by the SDK (attribute count/value length, events and
links), and batch/queue sizes are bounded.

Resource attributes contain only `service.name`, `service.version` and
`service.instance.id` (pod name, falling back to hostname). Service access to
traces is configured in the backend with least privilege. Recommended trace
retention is **7 days**, adjustable by the operator's administrator in the
backend; longer retention increases exposure to any unexpected attribute. The
Collector example does not attach home-identifying labels to logs or traces.

Long-running work spanning several reconciles is correlated by its durable
domain identifier, not by a trace ID: migration `OperationUID`/`RequestID`,
backup request ID, configuration hash, and repository generation are projected
as `operation_id` in status/log context where available. These IDs survive
restarts and sampling. They are never metric labels or default span attributes.

## Logs and Collection

The operator keeps zap structured logging and stdout. A log created inside a
valid active span carries `trace_id` and `span_id` in addition to `event`,
`controller`, and the existing reconcile context. When no span is active those
fields are absent rather than fabricated. Durable `operation_id` appears only
for operations that have a persisted identifier. The
[Collector example](../examples/otel-collector/README.md) reads the operator
manager container's stdout with `filelog` and forwards logs independently of
traces and metrics. Direct OTLP log export from Go is deliberately not used.

## Diagnose telemetry failures

1. **Operator works, Collector is down:** confirm `/readyz` and reconcile
   progress are unaffected. Trace export failure is allowed to drop spans; a
   rate-limited operator log event `telemetry_export_failed` reports the safe
   error class without flooding logs. Restart or Configuration errors at startup
   are configuration failures, not Collector unavailability.
2. **No trace, but logs/metrics exist:** check `telemetry.traces.enabled`, the
   sampler ratio, the endpoint/CA/Secret mount, and the Collector receiver and
   exporter queue metrics. A sampled-out trace is expected; do not treat missing
   traces as missing reconciliation work.
3. **Collector health vs target health:** check the gateway's own health and
   Collector metrics (`otelcol_exporter_queue_size`, capacity and dropped/failed
   exports), plus Prometheus target `up` per operator pod. Collector liveness
   says nothing about whether each replica's `/metrics` scrape succeeded.
4. **Missing data is never health:** `HomeAssistantOperatorTelemetryUnavailable`
   and backend no-data states mean you cannot conclude the resources are healthy.
   A lost scrape or dropped span cannot reconstruct the missing value.
5. **Broken correlation:** correlate an alert's `kind`, `namespace`, `name` to
   `status.conditions`, then to structured logs via `trace_id`/`span_id` or
   durable `operation_id`, and then to the sampled trace if the backend received
   one. Aggregated counters without resource labels do not by themselves
   identify a resource.

The complete `prometheus → metrics backend`, `OTLP → traces backend`, and
`filelog → logs backend` example, its RBAC and NetworkPolicy, is in
[docs/examples/otel-collector - three-signal example](../examples/otel-collector/README.md).
