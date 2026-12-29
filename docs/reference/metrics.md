# Metrics

*Reference — every metric the operator exposes, its labels and what it means. Look things up here; it does not teach.*

The operator serves Prometheus/OpenMetrics data from its metrics endpoint. When
the chart's `metrics.enabled` is true the endpoint is `/metrics` on the metrics
Service, HTTPS and authenticated by default. See
[Monitor the operator](../how-to/monitor-operator.md) for the scrape setup.

Metric names and label values are a compatibility contract. New labels or values
are additive; renaming or removing a family is a breaking change.

## Standard controller-runtime metrics

The operator keeps controller-runtime's own families unchanged. They are not
duplicated here beyond the ones used in the common queries:

| Metric | Type | Labels | Meaning |
|--------|------|--------|---------|
| `controller_runtime_reconcile_total` | counter | `controller`, `result` | Finished reconciles by result |
| `controller_runtime_reconcile_errors_total` | counter | `controller` | Reconciles that returned an error |
| `controller_runtime_reconcile_time_seconds` | histogram | `controller` | Whole `Reconcile` duration |
| `controller_runtime_max_concurrent_reconciles` | gauge | `controller` | Worker limit |
| `controller_runtime_active_workers` | gauge | `controller` | Active workers |
| `workqueue_*` | counter/gauge/histogram | `name`, `controller`, … | Work queue depth, adds and wait time |
| `leader_election_master_status` | gauge | `name` | Whether this replica is the leader |
| `go_*`, `process_*` | various | — | Go runtime and process metrics |

`controller` is the reconciler name used at registration, for example
`homeassistantautomation` or `homeassistantconfiguration`.

## Webhook certificate rotation

| Metric | Type | Labels | Meaning |
|--------|------|--------|---------|
| `homeassistant_operator_webhook_certificate_conflicts_total` | counter | — | Concurrent updates to the self-managed webhook certificate Secret or `ValidatingWebhookConfiguration` rejected by optimistic concurrency and retried by cert-controller |

Occasional increments during a multi-replica rollout or certificate rotation are expected and are retried by the certificate controller. A sustained or increasing rate indicates contention between replicas that warrants investigation; readiness checks the local TLS listener and does not validate the remote CA bundle.

## Domain metrics

### Reconcile

| Metric | Type | Labels | Values |
|--------|------|--------|--------|
| `homeassistant_operator_reconcile_total` | counter | `controller`, `result` | `success`, `error`, `requeue`, `requeue_after` |
| `homeassistant_operator_reconcile_duration_seconds` | histogram | `controller` | Seconds |

`result` is classified exactly like `controller_runtime_reconcile_total` for the
same pass: an error wins over a requeue, `requeue_after` wins over `requeue`, and
anything else is `success`. A requeue is the operator's normal waiting path, not
a failure.

### Home Assistant API and WebSocket

| Metric | Type | Labels | Values |
|--------|------|--------|--------|
| `homeassistant_operator_ha_api_requests_total` | counter | `controller`, `operation`, `result`, `status_class` | see below |
| `homeassistant_operator_ha_api_request_duration_seconds` | histogram | `controller`, `operation` | Seconds |

`result`:

| Value | Meaning |
|-------|---------|
| `success` | A 2xx/3xx response, or the expected unauthenticated `401` health probe |
| `failure` | A 4xx/5xx response, a transport/TLS error, or a timeout |
| `canceled` | The context canceled the request before a result |

`status_class`:

| Value | Meaning |
|-------|---------|
| `2xx`, `3xx`, `4xx`, `5xx` | HTTP status class |
| `network` | Dial, TLS or connection failure with no HTTP response |
| `timeout` | A deadline or timeout expired |
| `other` | WebSocket success, cancellation, or an unusual result with no HTTP class |

The health-check exception is narrow: a `GET /api/` without an `Authorization`
header that returns `401` is `result="success"` with `status_class="4xx"`. The
same response to a token-bearing probe is a failure. No other path treats 401 as
success.

`controller` is the reconciler that owns the call. Calls made without a reconcile
context, and diagnostic calls, use `controller="unknown"`.

`operation` is a closed set:

| Request or command | `operation` |
|--------------------|-------------|
| `GET /api/` | `health` |
| `/auth/*` | `auth` |
| `/api/onboarding/backup/*` | `migration` |
| `/api/onboarding/*` | `bootstrap` |
| `/api/backup/*` | `backup` |
| `/api/services/*/*reload*` | `reload` |
| `/api/services/homeassistant/check_config` | `config_validate` |
| other `/api/services/*` | `service_call` |
| `/api/config/config_entries/flow*` | `config_flow` |
| `/api/config/config_entries/*` | `config_read`, `config_write` or `config_delete` by method |
| `/api/config/*` | `config_read`, `config_write` or `config_delete` by method |
| `/api/file_upload` | `file_upload` |
| WebSocket area/label/floor/entity/device registry | `registry` |
| WebSocket `http/config*`, `lovelace/*`, other `config/*` | `config_read` or `config_write` |
| WebSocket `backup/*` | `backup` |
| WebSocket `auth/*` | `auth` |
| Any other WebSocket command | `websocket` |
| No match | `other` |

Matching order puts `migration` before `bootstrap`, `config_flow` before the
generic config families, and `reload`/`config_validate` before `service_call`.

### Reload

| Metric | Type | Labels | Values |
|--------|------|--------|--------|
| `homeassistant_reload_total` | counter | `component`, `result` | `success`, `failed`, `skipped` |
| `homeassistant_reload_duration_seconds` | histogram | `component` | Seconds |
| `homeassistant_reload_retries_total` | counter | `component` | Extra attempts above the first |

`component` is `core_config`, `automation`, `scene`, `script` or `other`. Today
only `core_config` is emitted: the real hot-reload path for the core
configuration. The other values are reserved for future real reloads.

A restart is not a reload. Falling back to a restart produces no reload sample;
the restart is visible in conditions, pod state and the Home Assistant call
metrics. Automations, scenes and scripts are written through the config API and
do not reload Home Assistant.

### Home Assistant readiness

| Metric | Type | Labels | Values |
|--------|------|--------|--------|
| `homeassistant_operator_homeassistant_ready` | gauge | `namespace`, `name` | `1` ready, `0` not ready |

The value is a projection of the `HomeAssistant` resource's `Ready` condition for
its current generation. `Ready=True` is `1`, `Ready=False` is `0`. A missing
condition, `Ready=Unknown`, a condition older than the current generation, or a
deleted resource publishes **no series**. No series means unknown, not healthy.

This gauge is not a live probe. It is derived from the manager cache and does not
call Home Assistant on scrape.

### Home Assistant integration loading

| Metric | Type | Labels | Values |
|--------|------|--------|--------|
| `homeassistant_operator_ha_integration_loaded` | gauge | `namespace`, `name`, `integration` | `1` present in running instance, `0` absent |

`integration` is limited to the top-level YAML keys in the generated
`configuration.yaml` that name Home Assistant integration domains. It is not
the full `components` list returned by `GET /api/config` (typically ~200
entries). Top-level keys are validated as lowercase domain names; includes,
`packages`, `default_config` expansion and config-entry-only integrations are
not expanded. To keep status bounded, at most 64 top-level domains may be
declared and each domain name is limited to 64 bytes; a configuration outside
these bounds makes the observation unavailable instead of publishing a partial
result. On Home Assistant 2026.8+ a literal `http:` mapping delivered through
the API is omitted from `configuration.yaml`, so `http` is not represented by
this metric; when the operator uses `http: !include http.yaml`, the section
remains in the file and the observer may publish an `http` series.

A `0` is a desired-versus-running difference: the generated configuration may
not yet be applied by Home Assistant (a reload or restart is pending, including
with `autoReload` disabled), or the declared integration's setup may have
failed. The value alone does not prove that setup was attempted.

The gateway is the last successful observation made during Home Assistant
reconciliation, not a live probe:

- A declared domain is `1` when it is present in `GET /api/config` `components`
  and `0` when it is absent from the running instance.
- Values are published only after a successful authenticated `GET /api/config`
  while the instance reports `state="RUNNING"` and the stored observation still
  matches the current `configuration.yaml` content hash, the current
  `HomeAssistant` generation, the current serving pod UID, the running
  `home-assistant` container ID (so a liveness container restart also
  invalidates the result) and, for dedicated accounts, a verified
  `OperatorCredentialReady` condition.
- If the API is unavailable, its `/api/config` response exceeds the bounded
  response limit, the instance is starting or not ready, the token is missing,
  the configuration cannot be parsed, the serving pod is missing or replaced,
  the Home Assistant container restarted, or the configuration changes before
  the next observation, **all series for that instance are withheld**. Absence
  is unknown, not healthy and not a `0`; instance availability is covered by
  `homeassistant_operator_homeassistant_ready`.
- When `Ready` is current-generation and an `IntegrationsReady` projection
  exists, an invalid stored observation downgrades that projected status to
  `unknown` in `homeassistant_operator_resource_condition`, so condition and
  per-integration metrics agree. If `Ready` is missing or stale, the condition
  projection exposes only synthetic `Ready=unknown` and no `IntegrationsReady`
  series.
- A successful observation with no declared top-level domains publishes no
  integration series.

The matching `IntegrationsReady` condition on `HomeAssistant` carries the
`DeclaredIntegrationNotRunning` reason and the missing domain names in its
message; see [Status conditions](conditions.md).

### Managed resources

| Metric | Type | Labels | Values |
|--------|------|--------|--------|
| `homeassistant_operator_managed_resources` | gauge | `kind` | `>= 0` |

`kind` is one of `HomeAssistant`, `HomeAssistantConfiguration`,
`HomeAssistantSecrets`, `HomeAssistantAutomation`, `HomeAssistantScene`,
`HomeAssistantScript`, `HomeAssistantIntegration`, `HomeAssistantFloor`,
`HomeAssistantArea`, `HomeAssistantLabel`, `HomeAssistantCommunityRepository`,
`HomeAssistantDashboard` or `HomeAssistantMigration`.

A complete snapshot publishes a series for every kind, including zero on an empty
fleet. If any kind cannot be listed, the whole snapshot is cleared, the gauge has
no series and `homeassistant_operator_resource_observer_synced` is `0`.

### Resource conditions

| Metric | Type | Labels | Values |
|--------|------|--------|--------|
| `homeassistant_operator_resource_condition` | gauge | `kind`, `namespace`, `name`, `condition`, `status` | `true`, `false`, `unknown`; one-hot |
| `homeassistant_operator_resource_observer_synced` | gauge | — | `1` complete snapshot, `0` untrusted |

Each condition publishes three series (one per status value) so comparisons are
simple: `status="true"` is `1` when the condition is true and `0` otherwise. A
missing or stale `Ready` is published as `status="unknown"`, never as `true`.
No other condition type is invented.

Values come from `status.conditions` in the manager cache; scrapes do not read
the API or parse logs. `reason`, `message`, UID and generation are not labels;
the condition itself carries the reason and message. A deleted resource
disappears after the next snapshot. A re-created resource is rebuilt from its
current conditions; a restarted observer starts with an empty snapshot.

Each operator replica publishes its own snapshot independently of leader
election. Series are scoped to the operator cache's configured namespaces; no
series are produced outside `WATCH_NAMESPACES`. A missing scrape or incomplete
snapshot is missing telemetry, not evidence that resources are healthy.

## Cardinality

| Family | Upper bound | Grows with resource count? |
|--------|-------------|----------------------------|
| `homeassistant_operator_reconcile_total` | 13 controllers × 4 results | No |
| `homeassistant_operator_reconcile_duration_seconds` | 13 | No |
| `homeassistant_operator_ha_api_requests_total` | 13 × 16 operations × 3 results × 7 classes | No |
| `homeassistant_operator_ha_api_request_duration_seconds` | 13 × 16 | No |
| `homeassistant_reload_total` | 5 components × 3 results | No |
| `homeassistant_reload_duration_seconds` | 5 | No |
| `homeassistant_reload_retries_total` | 5 | No |
| `homeassistant_operator_homeassistant_ready` | Number of instances | Yes, deliberately |
| `homeassistant_operator_ha_integration_loaded` | Instances × 64 declared top-level domains (max) | Yes, configuration-derived |
| `homeassistant_operator_managed_resources` | 13 | No |
| `homeassistant_operator_resource_condition` | Resources × conditions × 3 | Yes, existing contract |

No domain metric uses a resource UID, URL, host, path, error text, message, pod,
instance or replica as a label. The only identity labels are `kind`,
`namespace` and `name`; the only configuration-derived label is `integration`
on `homeassistant_operator_ha_integration_loaded`.

## Common queries

```promql
# Reconcile results per controller
sum by (controller, result) (rate(homeassistant_operator_reconcile_total[5m]))

# Reconcile error ratio per controller
sum by (controller) (rate(homeassistant_operator_reconcile_total{result="error"}[10m]))
  /
sum by (controller) (rate(homeassistant_operator_reconcile_total[10m]))

# Average reconcile duration per process
rate(controller_runtime_reconcile_time_seconds_sum[15m])
  / rate(controller_runtime_reconcile_time_seconds_count[15m])

# Resources whose Ready is stale or missing
homeassistant_operator_resource_condition{condition="Ready",status="unknown"} == 1

# Home Assistant calls per operation
sum by (controller, operation) (rate(homeassistant_operator_ha_api_requests_total[5m]))

# Home Assistant call failures by controller and status class
sum by (controller, status_class) (
  rate(homeassistant_operator_ha_api_requests_total{result="failure"}[10m])
)

# Share of calls failing with 5xx, network or timeout
sum by (controller) (
  rate(homeassistant_operator_ha_api_requests_total{
    result="failure",status_class=~"5xx|network|timeout"
  }[5m])
)
  /
sum by (controller) (rate(homeassistant_operator_ha_api_requests_total[5m]))

# p95 Home Assistant call duration
histogram_quantile(0.95,
  sum by (le, controller, operation) (
    rate(homeassistant_operator_ha_api_request_duration_seconds_bucket[5m])
  )
)

# Home Assistant instances the operator reports as not ready
min by (namespace, name) (homeassistant_operator_homeassistant_ready) == 0

# Declared YAML integrations absent from the running instance
min by (namespace, name, integration) (
  homeassistant_operator_ha_integration_loaded
) == 0

# Managed resources per kind
max by (kind) (homeassistant_operator_managed_resources)

# A snapshot that cannot be trusted
min(homeassistant_operator_resource_observer_synced) == 0
```

## Missing data

- An absent series is unknown, not healthy.
- `homeassistant_operator_resource_observer_synced == 0` means every
  cache-derived series (conditions, readiness, integration loading and counts)
  is withheld.
- `homeassistant_operator_ha_integration_loaded` is withheld per instance when
  its observation is unavailable, stale against the current configuration, the
  serving pod was replaced, the Home Assistant container restarted, or the
  instance is not ready. A missing series does not mean an integration is
  present in the running instance.
- A counter or histogram is per process. A restart resets it, and each replica
  reports its own.
- With more than one replica, aggregate with `sum by`/`max by`/`min by` and never
  group by `pod` or `instance`; otherwise one target produces several alerts.
- `homeassistant_reload_*` is emitted only for a real hot reload. A missing series
  after a restart fallback is expected.
