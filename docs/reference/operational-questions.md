# Operational questions

*Reference — the operational questions to ask about each controller, and the evidence that answers them. Look things up here; it does not teach.*

This page answers one question for every controller the operator actually runs: *can
I tell whether this thing is working, how long it takes, whether its Home Assistant
calls are failing, whether it is durably degraded, and how long a change takes to
become `Ready` — and if not, what exactly is missing?*

It is a map of **existing** evidence. Nothing here adds a metric, a log, a panel or
an alert, and nothing here promises telemetry that does not exist. Where the
operator cannot answer a question, the entry says so and explains why. A gap is a
result, not an omission.

## How to read the answer status

Every controller × question pair carries one of four states:

| Status | Meaning |
|--------|---------|
| `available` | The operator exposes a confirmed method that answers the question. The method is named and can be used as written. |
| `partial` | Part of the answer exists; the missing part is named in the same row, and the available part does not cover the whole question. |
| `gap` | No confirmed method exists. The row explains what is missing; missing data is unknown, not healthy. |
| `not applicable` | The question cannot apply to this controller, with a reason. Where another controller answers it, that controller is named. |

Two rules apply everywhere on this page:

1. **Missing data is not health.** An absent series, an empty panel or a silent log
   means the operator did not report — it does not mean the resource is fine.
2. **A successful reconcile is not a ready resource.** The reconcile result says the
   controller finished a pass without returning an error. It does not say the desired
   state was reached.

## Controllers

The inventory comes from the registrations in the operator entry point, not from file
names or CRD types. The `controller` column is the exact value of the `controller`
label in the standard metrics.

| Controller (metric label) | Resource | Role | Calls Home Assistant |
|---------------------------|----------|------|----------------------|
| `homeassistant` | `HomeAssistant` | Instance lifecycle: PVC, StatefulSet, Service, NetworkPolicy, TLS/exposure, bootstrap and credentials, backup configuration and observation, ban recovery | Yes — REST and WebSocket |
| `homeassistantsecrets` | `HomeAssistantSecrets` | Composes `secrets.yaml` into a generated ConfigMap and a StatefulSet hash annotation | No |
| `homeassistantconfiguration` | `HomeAssistantConfiguration` | Generates `configuration.yaml`, chooses hot reload or restart, validates it and reloads the changed sections | Yes — REST |
| `homeassistantautomation` | `HomeAssistantAutomation` | Writes one automation through the REST config API and removes it on delete | Yes — REST |
| `homeassistantscene` | `HomeAssistantScene` | Writes one scene through the REST config API | Yes — REST |
| `homeassistantscript` | `HomeAssistantScript` | Writes one script through the REST config API | Yes — REST |
| `homeassistantintegration` | `HomeAssistantIntegration` | Runs Home Assistant's Config Flow, adopts an existing entry, removes it on delete | Yes — REST |
| `homeassistantfloor` | `HomeAssistantFloor` | Maintains the floor registry | Yes — WebSocket |
| `homeassistantlabel` | `HomeAssistantLabel` | Maintains the label registry | Yes — WebSocket |
| `homeassistantarea` | `HomeAssistantArea` | Maintains the area registry and resolves floor and label references | Yes — WebSocket |
| `homeassistantcommunityrepository` | `HomeAssistantCommunityRepository` | Fetches, validates, installs and activates a HACS-compatible extension | Yes for activation; the repository download is not Home Assistant |
| `homeassistantdashboard` | `HomeAssistantDashboard` | Maintains a storage-mode dashboard and detects drift | Yes — REST and WebSocket |
| `homeassistantmigration` | `HomeAssistantMigration` | State machine for backup, restore, cutover and verification, plus read-only adoption of imported objects | Yes — read-only checks; the copy itself runs in a worker Job |

Three components are **not** controllers and therefore have no `controller_*` series of
their own:

- the resource-condition observer (a manager runnable that publishes the shared
  condition gauges, Home Assistant readiness, declared integration loading and
  managed-resource counts on every
  replica),
- the bootstrap state machine and backup logic (methods of `HomeAssistantReconciler`,
  counted under `homeassistant`),
- the migration worker (a separate Job; its work is not part of the operator's
  reconcile metrics).

## Questions

| ID | Topic | Question | Why it matters |
|----|-------|----------|----------------|
| `REC-1` | Reconcile outcome | Did the last reconciliation end in success, error, or a requeue? | Separates a hard fault from the operator's normal waiting. |
| `REC-2` | Reconcile duration | How long does one reconciliation take, and is it getting slower? | Finds slow dependencies and reconcilers that block their worker. |
| `API-1` | Home Assistant call volume | How many Home Assistant calls does this controller make, and at what rate? | Detects load and unexpected polling before Home Assistant suffers. |
| `API-2` | Home Assistant call errors | Are Home Assistant calls failing, and why? | Separates a rejected request from a stalled or missing instance. |
| `API-3` | Home Assistant call latency | How long does a Home Assistant call take? | Distinguishes a slow instance from a slow controller. |
| `DEG-1` | Durable degradation | Is the resource durably degraded, rather than transiently waiting or missing data? | Prevents a stuck resource from being read as "still starting". |
| `READY-1` | Change to readiness | How long does a change take to reach `Ready=True` for that same generation? | Measures the impact of a change and detects regressions. |

## Coverage matrix

`a` = available, `p` = partial, `g` = gap, `–` = not applicable. Every cell is
explained in the controller's own section below.

| Controller | REC-1 | REC-2 | API-1 | API-2 | API-3 | DEG-1 | READY-1 |
|------------|-------|-------|-------|-------|-------|-------|---------|
| `homeassistant` | a | a | a | a | a | a | p |
| `homeassistantsecrets` | a | a | – | – | – | p | p |
| `homeassistantconfiguration` | a | a | a | a | a | p | p |
| `homeassistantautomation` | a | a | a | a | a | p | p |
| `homeassistantscene` | a | a | a | a | a | p | p |
| `homeassistantscript` | a | a | a | a | a | p | p |
| `homeassistantintegration` | a | a | a | a | a | p | p |
| `homeassistantfloor` | a | a | a | a | a | p | p |
| `homeassistantlabel` | a | a | a | a | a | p | p |
| `homeassistantarea` | a | a | a | a | a | p | p |
| `homeassistantcommunityrepository` | a | a | a | a | a | a | p |
| `homeassistantdashboard` | a | a | a | a | a | p | p |
| `homeassistantmigration` | a | a | p | p | a | a | p |

## Answers by controller

The shared answers are written once and referenced; each controller section adds
the specific conditions, status fields and limits that apply to it.

### Shared answers

**REC-1 — available.** Read
`controller_runtime_reconcile_total{controller="<name>",result=~"success|error|requeue|requeue_after"}`
and `controller_runtime_reconcile_errors_total{controller="<name>"}`. `error` only
appears when the reconciler returned an error; `requeue_after` is this operator's
normal waiting path. All four series exist from controller start, so an absent series
means the controller is not running in that process.

**REC-2 — available.** Read
`controller_runtime_reconcile_time_seconds{controller="<name>"}`. Use
`rate(..._sum)/rate(..._count)` for an average, `histogram_quantile` on `_bucket`, or
the native histogram directly. It measures the whole `Reconcile` call, including any
sleep or retry loop inside it.

**API-1 — available.** Read
`homeassistant_operator_ha_api_requests_total{controller="<name>"}`. The rate over a
window gives calls per second; group by `operation` to separate health, bootstrap,
config reads and writes, reloads, backups, registry calls and WebSocket commands.
Calls made without a reconcile context (tests and diagnostics) carry
`controller="unknown"`.

**API-2 — available with a bounded reason.** Read
`homeassistant_operator_ha_api_requests_total{controller="<name>",result="failure"}` and
group by `status_class` and `operation`. `4xx` separates rejected requests from `5xx`,
`network` and `timeout`. The series deliberately carries no response body, URL or error
text, so the exact rejected field is not in the metric; read `status.conditions` and the
structured log for that.

**API-3 — available.** Read
`homeassistant_operator_ha_api_request_duration_seconds{controller="<name>",operation="..."}`.
Use `histogram_quantile` over `_bucket`; an average hides the slow calls. The histogram
covers the whole HTTP request or WebSocket command, including the connection handshake
for WebSocket operations.

**READY-1 — partial.** You can confirm that readiness refers to the current generation:
`Ready=True` together with `observedGeneration` equal to `metadata.generation`. Its
`lastTransitionTime` is the end of the measurement. The operator does not record when
a generation was created, so a full elapsed time is only derivable for the initial
creation (from `metadata.creationTimestamp`) and only while that first generation is
still the current one. Any later change has no recorded start time — see
[Change to readiness](#change-to-readiness).

### `homeassistant`

*Metric label:* `homeassistant`. *Conditions:* `Ready`, `BootstrapReady`,
`OperatorCredentialReady`, `Degraded`, `IntegrationsReady`, `BanRecoveryFailed`,
`DevicesReady`, `SchedulingReady`, `BackupConfigured`, `BackupObservationReady`,
`BackupKeyProtected`, `BackupRequestReady`, `CertManagerAvailable`, `ExposureReady`.

| Question | Status | How to answer | Limits |
|----------|--------|---------------|--------|
| REC-1 | available | Shared method. In addition, `Ready`, `Reconciling` and `Degraded` describe the same pass from the resource's point of view. | A `success` result with `Ready=False` is normal while the pod starts. |
| REC-2 | available | Shared method. Bootstrap health checks, credential verification and backup calls are inside the measured call. | The histogram does not separate pod-startup time from API time. |
| API-1 | available | Shared method. `operation` separates health, bootstrap, credential, backup and ban-recovery calls, so an unexpected polling loop is visible without reading logs. | Bootstrap and backup are methods of this reconciler and share `controller="homeassistant"` with the lifecycle pass; a worker Job is outside this process. |
| API-2 | available | Shared method. `status_class` separates credential rejection (`4xx`) from an unavailable instance (`5xx`, `network`, `timeout`); `OperatorCredentialReady` names the credential cause. | The response body, URL and error text are not labels; an unmapped failure is visible only as a class. |
| API-3 | available | Shared method, grouped by `operation`. | A connection that never establishes is classified as `network`/`timeout`, not as a latency sample. |
| DEG-1 | available | `Degraded=True` for 10 minutes raises the degradation alert. `Degraded` covers credential health; `IntegrationsReady=False` with reason `DeclaredIntegrationNotRunning` for 10 minutes raises `HomeAssistantOperatorDeclaredIntegrationNotRunning` (a desired-versus-running difference, which may be pending application or a setup failure) with the missing domains in the condition message. Its 10-minute window applies independently to each `(namespace, name, integration)` series: one integration must remain absent for the full 10 minutes, and gaps across different integrations do not combine. `Ready=False` with `Reconciling=False` covers other hard failures. | `Degraded` is not a general health flag: a crash-looping pod reports `Ready=False`, not `Degraded=True`. Read `Ready`, `Degraded` and `IntegrationsReady` together. |
| READY-1 | partial | Shared method. `status.phase`, `status.bootstrap.*` and `status.backup.*` give supporting timestamps for individual phases. | None of them is a recorded CR-change time; the initial-creation approximation is the only complete measurement. |

**Related signals:** alerts `HomeAssistantResourceNotReady`, `HomeAssistantResourceReadyUnknown`,
`HomeAssistantResourceDegraded`, `HomeAssistantOperatorDeclaredIntegrationNotRunning`,
`HomeAssistantResourceReconcilingStuck`; metric
`homeassistant_operator_ha_integration_loaded` for declared YAML integration
domains; dashboard panels `Ready`, `Not ready`, `Degraded`; events listed in
[Events](events.md).

### `homeassistantsecrets`

*Metric label:* `homeassistantsecrets`. *Condition:* `Ready`. *Status:*
`lastUpdated`, `observedGeneration`.

| Question | Status | How to answer | Limits |
|----------|--------|---------------|--------|
| REC-1 | available | Shared method. `Ready=True` with reason `SecretsGenerated` means the ConfigMap was written. | The reconcile does not wait for Home Assistant to load the file. |
| REC-2 | available | Shared method. | The controller performs no network calls, so the value is dominated by Kubernetes API and cache work. |
| API-1 | not applicable | This controller never contacts Home Assistant; it writes a `ConfigMap` and a `StatefulSet` annotation. The Home Assistant pod picks the file up on its next restart. | Calls made indirectly by the restart belong to `homeassistant`. |
| API-2 | not applicable | Same reason. A missing source `Secret` or key appears as `Ready=False`, reason `InvalidConfiguration`. | — |
| API-3 | not applicable | Same reason. | — |
| DEG-1 | partial | `Ready=False` with `Reconciling=False` is a hard failure; `Reconciling=True` means waiting for a referenced object. The 10-minute not-ready alert separates a transient state from a sustained one. | No `Degraded` condition exists on this kind. |
| READY-1 | partial | Shared method. `status.lastUpdated` is the last successful composition; it is not the CR-change time. | `Ready=True` means the ConfigMap exists, not that the running pod has restarted with it. |

**Related signals:** `HomeAssistantResourceNotReady` alert; `Ready resources` dashboard panel.

### `homeassistantconfiguration`

*Metric label:* `homeassistantconfiguration`. *Conditions:* `Ready`, `HTTPConfigReady`.
*Status:* `lastReloadTime`, `lastReloadMethod`, `configHash`, `observedGeneration`.

| Question | Status | How to answer | Limits |
|----------|--------|---------------|--------|
| REC-1 | available | Shared method. `Ready=False` with reason `InvalidConfiguration` or `ReloadFailed` is a real failure; `HomeAssistantResourceNotReady` fires after 10 minutes. | `ReloadFailed` is only reported for an explicitly requested hot reload; under `auto` a failure falls back to restart and may end as `Ready=True`. |
| REC-2 | available | Shared method. The hot-reload path polls for up to about 200 seconds while kubelet syncs the ConfigMap and verifies the file's SHA-256 in the pod, so a long call here is expected and visible. | The histogram mixes the checksum wait, validation and reload into one value. |
| API-1 | available | Shared method; `operation` separates `config_validate`, `reload` and HTTP-config reads/writes. | Each reconcile may call several operations; group by `operation` before reading the rate. |
| API-2 | available | Shared method plus the condition reasons. A `4xx` reload rejection is distinguishable from `5xx`/`network`, and the `reload` result separates hot reload from restart. | A rejected reload and a broken configuration file can still share a reason; the node detail is not a label. |
| API-3 | available | Shared method; `operation="reload"` measures the core reload call. | The histogram measures the HTTP call, not the kubelet sync wait inside the reconcile. |
| DEG-1 | partial | Sustained `Ready=False` with `Reconciling=False` plus the 10-minute alert. | No `Degraded` condition exists on this kind; a repeated fallback to restart is not reported as degradation. |
| READY-1 | partial | Shared method. `lastReloadTime` and `lastReloadMethod` record the last apply decision or hot reload; a restart is confirmed later by the `HomeAssistant` resource (`Ready` and pod rollout). | `lastReloadTime` is written before the strategy executes and is not the first `Ready=True`, so it cannot end a change-to-ready measurement on its own. |

**Related signals:** `HTTPConfigReady` reasons in [Status conditions](conditions.md);
`HomeAssistantResourceNotReady` alert.

### `homeassistantautomation`, `homeassistantscene`, `homeassistantscript`

*Metric labels:* `homeassistantautomation`, `homeassistantscene`,
`homeassistantscript`. *Conditions:* `Ready`, `ReloadReady`. *Status:*
`lastReloadTime`, `lastReloadMethod`, `lastError`, and a definition hash.

| Question | Status | How to answer | Limits |
|----------|--------|---------------|--------|
| REC-1 | available | Shared method. `Ready=True` with `AutomationGenerated` / `SceneGenerated` / `ScriptGenerated` means Home Assistant accepted the write. | A `success` reconcile with `Ready=False` happens while waiting for the token or instance. |
| REC-2 | available | Shared method. | The value includes one REST write and, for the initial pass, the finalizer add. |
| API-1 | available | Shared method; a write is `operation="config_write"` and a delete is `config_delete`. | Each changed resource causes one write per reconcile whose hash differs; an unchanged resource makes no write. |
| API-2 | available | Shared method plus the condition reasons. A rejected write is `4xx`; an unavailable instance is `5xx`/`network`/`timeout`. | `ReloadReady=True` still means the write was accepted, not that a reload ran; no reload call is made for these kinds. |
| API-3 | available | Shared method; `operation="config_write"` or `config_delete`. | — |
| DEG-1 | partial | Sustained `Ready=False` with `Reconciling=False` and the 10-minute alert. | No `Degraded` condition; a resource rejected by Home Assistant is reported as not ready, not as degraded. |
| READY-1 | partial | Shared method. `lastReloadTime` marks the successful apply when the hash changed. | It is the last apply, not the first readiness of a generation, and there is no recorded change time. |

**Related signals:** `ReloadReady` reasons in [Status conditions](conditions.md). A
successful reload is deliberately not a Kubernetes Event; see [Events](events.md).

### `homeassistantintegration`

*Metric label:* `homeassistantintegration`. *Condition:* `Ready`. *Status:*
`entryID`, `entryOrigin`, `configHash`, `flowAttempt`, `lastError`.

| Question | Status | How to answer | Limits |
|----------|--------|---------------|--------|
| REC-1 | available | Shared method. `Ready=True` with `IntegrationConfigured` or `AlreadyConfigured` means the entry exists. | Adoption and reconfiguration are both successes; the reason distinguishes them. With `spec.steps`, `flowAttempt` shows the failure count, the next attempt, or that the outcome is unknown and nothing is retried. |
| REC-2 | available | Shared method. | A Config Flow call can dominate the value. |
| API-1 | available | Shared method; flows are `operation="config_flow"`, entry reads `config_read`, writes `config_write`, removals `config_delete`. | Each reconcile may list entries before deciding, so a steady read rate is expected. |
| API-2 | available | Shared method plus the condition reasons. `4xx` separates a rejected flow from `5xx`/`network`/`timeout`. | The flow step and the response body are not labels. |
| API-3 | available | Shared method, grouped by operation. | A flow can make several calls; read the per-operation series, not one total. |
| DEG-1 | partial | Sustained `Ready=False` with `Reconciling=False` plus the 10-minute alert. | No `Degraded` condition; a rejected config flow is a failure but not a degradation signal. |
| READY-1 | partial | Shared method. `status.entryID` confirms which entry belongs to the resource; `configHash` shows the applied revision. | Neither is a timestamp, and the change time is not recorded. |

**Related signals:** `IntegrationFailed` event in [Events](events.md);
`HomeAssistantResourceNotReady` alert.

### `homeassistantfloor`, `homeassistantlabel`, `homeassistantarea`

*Metric labels:* `homeassistantfloor`, `homeassistantlabel`, `homeassistantarea`.
*Condition:* `Ready`. *Status:* `floorID` / `labelID` / `areaID`, `lastError`.

| Question | Status | How to answer | Limits |
|----------|--------|---------------|--------|
| REC-1 | available | Shared method. `Ready=True` with `FloorReady`, `LabelReady` or `AreaReady` means the registry entry was created or updated. | `FloorNotFound` on an area is the documented waiting reason; `Reconciling=True`. |
| REC-2 | available | Shared method. | The WebSocket handshake is inside the measured call. |
| API-1 | available | Shared method; registry traffic is `operation="registry"` and a handshake is `auth`. | An area reconcile may read the floor and label registries before writing, so one reconcile can produce several samples. |
| API-2 | available | Shared method plus the condition reasons. WebSocket failures are `network`, `timeout` or `other`. | The Home Assistant WebSocket error code is not a metric label; read `status.lastError`. |
| API-3 | available | Shared method; WebSocket duration includes handshake and command. | — |
| DEG-1 | partial | Sustained `Ready=False` with `Reconciling=False` and the 10-minute alert. | No `Degraded` condition. |
| READY-1 | partial | Shared method. The registry ID in status confirms the object exists in Home Assistant. | No change timestamp is recorded. |

**Related signals:** `HomeAssistantResourceNotReady` alert; `NotReady resources`
dashboard table (the `kind` filter selects the resource type).

### `homeassistantcommunityrepository`

*Metric label:* `homeassistantcommunityrepository`. *Condition:* `Ready`, `Reconciling`,
`Degraded`. *Status:* `phase`, `installedVersion`, `installingSince`, `nextRetryTime`.

| Question | Status | How to answer | Limits |
|----------|--------|---------------|--------|
| REC-1 | available | Shared method. `Ready=True` with reason `Installed` means the exact ref is installed and activated. `status.phase` carries the same information. | `Ready=False` with `Reconciling=True` is progress, not failure; `phase=Failed` is the failure. |
| REC-2 | available | Shared method. Installation and materialization polling happen inside the call. | The measured value includes waiting for a pod rollout during integration materialization. |
| API-1 | available | Shared method counts Home Assistant activation reloads and polls. | The repository download goes to GitHub, not Home Assistant, so it is not in this counter. |
| API-2 | available | Shared method plus the condition reasons. A `network` class means a transport failure on a Home Assistant call; the condition reason distinguishes the stage. | GitHub download failures are not counted in this metric. |
| API-3 | available | Shared method for Home Assistant calls. | The GitHub download is not timed by this histogram. |
| DEG-1 | available | `Degraded=True` exactly when `status.phase=Failed`, and the 10-minute degradation alert fires. `Reconciling=True` distinguishes progress. For transient repository fetch or release lookup failures, `status.nextRetryTime` gives the earliest retry, including the default delay or a longer GitHub-requested delay. | Degraded is a phase mirror, so read `reason` for the cause. A spec change bypasses the retry deadline; this field does not cover installer-side download retries. |
| READY-1 | partial | Shared method. `status.installingSince` marks when installation started; `installedVersion` confirms which ref succeeded. | `installingSince` is not the CR-change time, and it is reset on a new attempt. |

**Related signals:** `Repository*` events, `status.phase` in
[Status conditions](conditions.md); `HomeAssistantResourceDegraded` alert.

### `homeassistantdashboard`

*Metric label:* `homeassistantdashboard`. *Condition:* `Ready` (imported dashboards
also carry `MigrationAdoption`). *Status:* `dashboardID`, `urlPath`, `sourceHash`,
`lastError`.

| Question | Status | How to answer | Limits |
|----------|--------|---------------|--------|
| REC-1 | available | Shared method. `Ready=True` with `DashboardConfigured` means the stored dashboard matches the desired content. | An imported dashboard stays `Ready=False` by design while adoption is read-only. |
| REC-2 | available | Shared method. | The dashboard listing and save calls are inside the value. |
| API-1 | available | Shared method; list/read is `config_read`/`registry` and a save is `config_write`. | A ConfigMap watch event can cause an extra reconcile without a Home Assistant call; compare the reconcile and call counts. |
| API-2 | available | Shared method plus the condition reasons. `HomeAssistantUnavailable` appears as a `5xx`/`network`/`timeout` class and as the condition reason. | A write failure and a path conflict both need `status.lastError`; the metric carries only the class. |
| API-3 | available | Shared method. | — |
| DEG-1 | partial | Sustained `Ready=False` with `Reconciling=False` and the 10-minute alert. | No `Degraded` condition; an imported dashboard that is intentionally not synchronised looks not ready. |
| READY-1 | partial | Shared method. `sourceHash` proves which content was saved; `urlPath`/`dashboardID` confirm the target. | No change timestamp is recorded. |

**Related signals:** `HomeAssistantResourceNotReady` alert. An imported dashboard can
stay `Ready=False` for as long as adoption is read-only; that is not a failure.

### `homeassistantmigration`

*Metric label:* `homeassistantmigration`. *Conditions:* `Ready`, `Reconciling`,
`Degraded`, plus `Progressing`. *Status:* `phase` only.

| Question | Status | How to answer | Limits |
|----------|--------|---------------|--------|
| REC-1 | available | Shared method. `Ready` is derived from `status.phase`: `True` only for `Completed` with `MigrationVerified`; `False` with `Reconciling=True` for normal progress; `False` with `Degraded=True` for `Blocked`. | An unclassified phase reports `Ready=Unknown`, never success. |
| REC-2 | available | Shared method. The reconciler performs reads and Kubernetes work; the data copy runs in a separate worker Job and is not counted here. | A long migration is not a long reconcile: progress is phase-driven. |
| API-1 | partial | The operator's own read-only checks are counted (`operation="migration"`, `backup`, `health`). | The copy itself runs in a worker Job outside the operator process and is not counted here. |
| API-2 | partial | Operator-side calls are classified by result and status class; worker failures remain visible only through the phase and `Blocked`/`Outgoing` reasons. | A failed worker is not an operator HTTP call and cannot appear in this metric. |
| API-3 | available | Shared method for operator-side calls. | Worker duration is reported by the Job, not by this histogram. |
| DEG-1 | available | `Degraded=True` for `Blocked` (except cancellation in progress), and the 10-minute degradation alert fires. `Unknown` is not degradation. | `Blocked` covers invalid or unavailable inputs, approvals, evidence and isolation — not only Home Assistant failures. |
| READY-1 | partial | Shared method. `Ready=True` requires the final verified phase. | Migration status has no timestamps at all; only `lastTransitionTime` exists. |

**Related signals:** the phase table in [Status conditions](conditions.md);
`HomeAssistantResourceDegraded` alert.

## Reconciling, waiting and failing

The operator is level-triggered: a missing prerequisite schedules another pass instead
of returning an error. The distinction is visible in conditions, not in the reconcile
result alone.

| Observation | Reading |
|-------------|---------|
| `Ready=False`, `Reconciling=True`, waiting reason (`HANotReady`, `TokenNotAvailable`, `HomeAssistantNotFound`, `WaitingForConfiguration`, `FloorNotFound`, `DependencyPending`, `Pending`) | Waiting. Normal, self-clearing. |
| `Ready=False`, `Reconciling=False`, specific reason (`InvalidConfiguration`, `ReloadFailed`, `DashboardWriteFailed`, `ConfigFlowFailed`, `*Failed`) | Hard failure. Needs attention. |
| `Ready=Unknown` | Unconfirmed state: no `Ready` yet, `observedGeneration` older than `metadata.generation`, or an uncertain external outcome. Never success. |
| `Degraded=True` | A durable impairment where the model distinguishes one: credential health, a failed repository install, or a blocked migration. Waiting alone never sets it. |
| No series, `observer_synced == 0`, or no scrape | Missing data. Not health. |

`controller_runtime_reconcile_total{result="requeue_after"}` is the metric form of the
first row, not of the second: a waiting reconcile returns `RequeueAfter` with a nil
error. `result="error"` is reserved for a returned error, which also triggers
rate-limited backoff.

### What a reconcile result does not prove

- A successful reconcile does **not** mean `Ready=True`: a pass may schedule the next
  check, or wait on a dependency that has no event.
- A failed reconcile does **not** mean the resource is broken: a transient Kubernetes
  API conflict also counts as `error`.
- `Ready=True` does **not** mean Home Assistant applied everything: for
  `HomeAssistantSecrets` the file still needs the pod restart, and for automations the
  write is accepted before Home Assistant executes anything.

### The same condition name means different things

`Ready` is the only condition type present on all thirteen kinds, but its meaning is
defined by each controller. Reading `Ready=True` as "the feature works" is wrong for most
of them.

| Kind | `Ready=True` means | It does not mean |
|------|--------------------|------------------|
| `HomeAssistant` | The StatefulSet reports a ready replica | Bootstrap finished (`BootstrapReady`), the credential is healthy (`OperatorCredentialReady`), or backups ran (`BackupObservationReady`) |
| `HomeAssistantSecrets` | The generated `secrets.yaml` ConfigMap was written | The running pod has restarted with it |
| `HomeAssistantConfiguration` | `configuration.yaml` was generated and applied, or a restart was requested | The running pod has loaded the new file when a restart is still pending |
| `HomeAssistantAutomation` / `Scene` / `Script` | Home Assistant accepted the REST write | A reload ran, or the automation fired |
| `HomeAssistantIntegration` | A config entry exists and is held by this resource; `entryOrigin` tells whether it was created or adopted | The integration is functioning or its devices are available |
| `HomeAssistantFloor` / `Label` / `Area` | The registry entry was created or updated | Entities reference the area, floor or label |
| `HomeAssistantCommunityRepository` | The exact ref is installed and activation was confirmed | The extension behaves correctly at runtime |
| `HomeAssistantDashboard` | The stored dashboard matches the desired content | The dashboard renders correctly in the browser |
| `HomeAssistantMigration` | Every stage was verified and both approvals bound the current digests | The migrated instance is healthy beyond the defined verification |

`Reconciling` follows the same rule: it means the controller is working or waiting, with
a stable reason, and it clears to `False` with `AsExpected` on success. `Degraded` is
narrower still: only three kinds set it, and only for the impairment their model
distinguishes.

### Persistence, thresholds and what is not an SLO

The operator does not store "degraded since". Persistence is evaluated by the alerting
rules, not by the controller: the same status looks identical after one minute and after
one day. The only age information in the resource itself is the condition's
`lastTransitionTime`, which records when the current value was set.

| Signal | Window | Reading | Tuning |
|--------|--------|---------|--------|
| `Ready=False` | 10 minutes | Sustained not-ready | A starting value; tune the `for` per cluster |
| `Ready=Unknown` | 10 minutes | Sustained unconfirmed state or stale generation | Silencing it hides the "we cannot tell" case |
| `Degraded=True` | 10 minutes | Sustained impairment where modelled | Same |
| `Reconciling=True` | 30 minutes | Slow dependency, informational | Not a failure; raises only for attention |
| Missing telemetry | 10 minutes | No complete snapshot or no scrape | Silencing it would make the fleet look green without evidence |

These windows are **operational thresholds, not service-level objectives**: they damp
normal reconciliation and are not a guarantee, an SLO or a supported availability target.
For installation and tuning, see
[metrics collection](../ecosystem/metrics-collection.md#install-example-alerts-and-dashboard).

Two further distinctions matter when the state persists:

- `Unknown` is not degradation. A resource can sit in `Unknown` for a long time while its
  external outcome cannot be confirmed; the unknown alert fires, not the degraded alert.
- A waiting resource and a failed resource both show `Ready=False`. `Reconciling=True`
  plus a waiting reason is the difference, and the reason is the only place the
  distinction is recorded. Once `Reconciling=False`, a specific non-waiting reason is a
  hard failure.

### Missing data, stale snapshots and scrape loss

Condition values are not read live. The observer rebuilds a snapshot from the manager
cache every 15 seconds, so a change can be up to 15 seconds old. The following table
separates "nothing is wrong" from "we cannot see anything".

| Observation | Meaning |
|-------------|---------|
| `homeassistant_operator_resource_observer_synced == 1` | A complete snapshot of all managed kinds was read from the cache |
| `homeassistant_operator_resource_observer_synced == 0` | At least one kind could not be listed; **the whole snapshot is cleared**, so no condition, readiness or integration-loading series appear for any kind |
| `absent(homeassistant_operator_resource_observer_synced)` | No scrape reached the operator, or metrics are disabled |
| A single condition series missing | The resource has no such condition (for example, `Degraded` exists only on three kinds) |
| An `integration` series missing from `homeassistant_operator_ha_integration_loaded` | Either no current successful observation is available (API, serving pod/container identity or instance readiness unavailable), the integration is not a top-level declared domain (for example includes, packages or config-entry-only integrations), or no top-level domains are declared and a successful current observation emits no series. A successful current observation with declared domains emits `0`/`1` for each domain; absence is not proof the integration is present. |
| Counters reset to zero | The operator restarted; condition `lastTransitionTime` survives, series history does not |

Consequences:

- One failed list hides every resource, not just the broken kind: `synced == 0` indicates a
  telemetry outage, not the state of individual resources.
- A deleted resource disappears from the series after the next refresh; a resource
  re-created with the same name is rebuilt from its current conditions, not from history.
- `WATCH_NAMESPACES` scopes the cache and the series identically. A resource outside the
  watched namespaces has no data, which is not the same as being healthy.
- With more than one replica, each publishes its own snapshot. Aggregating queries use
  `max by` to surface a problem and `min by` for the healthy view, so one replica cannot
  override another. The supported HA profile uses three replicas with a
  `minAvailable: 2` PDB; use the `a26346d9.homeassistant.io` Lease and pod readiness
  to observe the active leader and surviving endpoints. Missing series or an
  unsynchronized observer mean missing data, not a healthy state.
- With `webhook.failurePolicy: Ignore`, an accepted write is not evidence that
  admission validation ran while the webhook was unavailable; use `Fail` when
  strict rejection is required. Migration-isolation and migration-execution
  webhooks remain fail-closed regardless of the general setting.

## Change to readiness

`READY-1` is defined narrowly so that a partially observed interval is never reported
as a success.

**Start** — a change to the resource's spec, observed as a new `metadata.generation`.
**End** — the first `Ready=True` whose `observedGeneration` equals that generation.

The operator records the state and the generation, but not the moment the generation
appeared. Therefore:

| Situation | What you can conclude |
|-----------|-----------------------|
| Initial creation, no further edits, `Ready=True`, `observedGeneration == generation` | Elapsed time is `Ready.lastTransitionTime − metadata.creationTimestamp`. This is the only complete measurement available from the operator alone. |
| A later edit, `Ready=True`, `observedGeneration == generation` | The operator records neither when this generation appeared nor a new `Ready` transition if `Ready` stayed `True`, so `Ready.lastTransitionTime` may predate the edit. Use an external record for both the start and end of the interval (for example the Git commit that produced the change and a timestamped audit or deployment record); the condition alone is not a complete measurement. |
| `Ready=True` but `observedGeneration < metadata.generation` | The condition describes an older generation. There is **no** completed measurement, even though the status looks green. |
| The generation was replaced by another change before `Ready=True` | No completed measurement for the superseded generation; a later `Ready=True` does not belong to it. |
| The object was deleted, or never became ready | No completed measurement. `Ready=False` or a missing object is not a slow success. |
| `Ready=True` then `False` then `True` | `lastTransitionTime` is the **latest** transition; the first readiness moment is lost. For the first generation only, the creation-time subtraction still gives an upper bound. |

What the operator records per kind:

| Kind | Start evidence | End evidence | Verdict |
|------|----------------|--------------|---------|
| `HomeAssistant` | None for spec changes; creation time for the first generation | `Ready.lastTransitionTime`; `status.bootstrap.*` and `status.backup.*` timestamps for sub-steps | No reliable full measurement after the first generation |
| `HomeAssistantSecrets` | None; creation time for the first generation | `Ready.lastTransitionTime`; `status.lastUpdated` for the last successful write | No reliable full measurement; `lastUpdated` is not the first readiness |
| `HomeAssistantConfiguration` | None; creation time for the first generation | `Ready.lastTransitionTime`; `lastReloadTime` marks the strategy decision, not confirmation | No reliable full measurement; the reload timestamp is early, not late |
| `HomeAssistantAutomation` / `Scene` / `Script` | None; creation time for the first generation | `Ready.lastTransitionTime`; `lastReloadTime` marks the successful apply | No reliable full measurement; `lastReloadTime` is the last apply |
| `HomeAssistantIntegration` | None; creation time for the first generation | `Ready.lastTransitionTime`; `entryID` and `configHash` confirm the result | No reliable full measurement |
| `HomeAssistantFloor` / `Label` / `Area` | None; creation time for the first generation | `Ready.lastTransitionTime`; the registry ID confirms the result | No reliable full measurement |
| `HomeAssistantCommunityRepository` | `status.installingSince` marks the start of an installation attempt, not of the CR change | `Ready.lastTransitionTime`; `installedVersion` confirms the ref | No reliable full measurement; `installingSince` is later than the change |
| `HomeAssistantDashboard` | None; creation time for the first generation | `Ready.lastTransitionTime`; `sourceHash` confirms the saved content | No reliable full measurement |
| `HomeAssistantMigration` | None; creation time only | `Ready.lastTransitionTime`, and only at the verified phase | No reliable full measurement; status carries no timestamps beyond conditions |

In short: **no controller records the moment a generation was created**, so the elapsed
time from change to readiness is not measurable from operator data alone after the first
generation. The condition state, the generation match and the end time are reliable; the
start is not. Where a row above says "no reliable full measurement", an estimate is not a
measurement.

The condition metric exposes the stale-generation case directly: a missing `Ready` or
`Ready.observedGeneration` lower than `metadata.generation` is published as
`Ready=unknown`, so a stale generation cannot be mistaken for a green one.

`lastTransitionTime` answers when the value last changed, not when the generation became
ready. The two coincide only in the simple case above, which is why the start and end are
stated explicitly rather than pointing at a single timestamp.

## Signals you can use

### Metrics

All series below are exposed by the operator's metrics endpoint when it is enabled and
scraped.

| Metric | Type | Labels | Answers |
|--------|------|--------|---------|
| `controller_runtime_reconcile_total` | counter | `controller`, `result` | REC-1 |
| `controller_runtime_reconcile_errors_total` | counter | `controller` | REC-1 |
| `controller_runtime_terminal_reconcile_errors_total` | counter | `controller` | REC-1 |
| `controller_runtime_reconcile_panics_total` | counter | `controller` | REC-1 |
| `controller_runtime_reconcile_time_seconds` | histogram | `controller` | REC-2 |
| `controller_runtime_max_concurrent_reconciles` | gauge | `controller` | REC-2 (saturation) |
| `controller_runtime_active_workers` | gauge | `controller` | REC-2 (saturation) |
| `workqueue_depth` | gauge | `name`, `controller`, `priority` | REC-1 / REC-2 (backlog) |
| `workqueue_adds_total` | counter | `name`, `controller` | REC-1 / REC-2 (churn) |
| `workqueue_queue_duration_seconds` | histogram | `name`, `controller` | REC-2 (wait before work) |
| `workqueue_work_duration_seconds` | histogram | `name`, `controller` | REC-2 |
| `workqueue_retries_total` | counter | `name`, `controller` | REC-1 (rate-limited retries) |
| `leader_election_master_status` | gauge | `name` | REC-1 / REC-2 (which replica counts) |
| `homeassistant_operator_reconcile_total` | counter | `controller`, `result` | REC-1 (same classification as controller-runtime) |
| `homeassistant_operator_reconcile_duration_seconds` | histogram | `controller` | REC-2 |
| `homeassistant_operator_ha_api_requests_total` | counter | `controller`, `operation`, `result`, `status_class` | API-1, API-2 |
| `homeassistant_operator_ha_api_request_duration_seconds` | histogram | `controller`, `operation` | API-3 |
| `homeassistant_reload_total` | counter | `component`, `result` | Reload outcome |
| `homeassistant_reload_duration_seconds` | histogram | `component` | Reload duration |
| `homeassistant_reload_retries_total` | counter | `component` | Reload retries |
| `homeassistant_operator_homeassistant_ready` | gauge | `namespace`, `name` | DEG-1 (instance readiness) |
| `homeassistant_operator_ha_integration_loaded` | gauge | `namespace`, `name`, `integration` | DEG-1 (declared YAML integration loading) |
| `homeassistant_operator_managed_resources` | gauge | `kind` | Inventory size per managed kind |
| `homeassistant_operator_resource_condition` | gauge | `kind`, `namespace`, `name`, `condition`, `status` | DEG-1, READY-1 |
| `homeassistant_operator_resource_observer_synced` | gauge | — | Whether condition data is complete |

`homeassistant_reload_total`, `homeassistant_reload_duration_seconds` and
`homeassistant_reload_retries_total` are emitted by the real core-configuration
hot-reload path with `component="core_config"`. A restart does not increment them;
a configuration that falls back to restart produces no reload series. The other
component values are reserved for future real reloads and are not emitted today.

Useful queries:

```promql
# Reconcile results per controller over the last 15 minutes
sum by (controller, result) (rate(controller_runtime_reconcile_total[15m]))

# Reconcile error ratio
sum by (controller) (rate(controller_runtime_reconcile_errors_total[15m]))
  / sum by (controller) (rate(controller_runtime_reconcile_total{result=~"success|error|requeue|requeue_after"}[15m]))

# Average reconcile duration
rate(controller_runtime_reconcile_time_seconds_sum[15m])
  / rate(controller_runtime_reconcile_time_seconds_count[15m])

# Resources whose Ready is stale or missing (published as unknown)
homeassistant_operator_resource_condition{condition="Ready",status="unknown"} == 1

# Condition telemetry is incomplete
min(homeassistant_operator_resource_observer_synced) == 0

# Home Assistant call failures by controller and status class
sum by (controller, status_class) (
  rate(homeassistant_operator_ha_api_requests_total{result="failure"}[10m])
)

# p95 Home Assistant call duration by operation
histogram_quantile(0.95,
  sum by (le, controller, operation) (
    rate(homeassistant_operator_ha_api_request_duration_seconds_bucket[10m])
  )
)

# Home Assistant instances the operator reports as not ready
min by (namespace, name) (homeassistant_operator_homeassistant_ready) == 0

# Declared YAML integrations absent from the running instance
min by (namespace, name, integration) (
  homeassistant_operator_ha_integration_loaded
) == 0

# Managed resources per kind, including zero for a synced empty fleet
max by (kind) (homeassistant_operator_managed_resources)
```

### Logs

Every reconciler record carries `controller`, `resourceKind`, `namespace`, `name`,
`homeAssistant`, `operation`, `entryPoint`, `correlationID` and a stable `event`. Use
`correlationID` to follow one attempt, and `event` rather than the human-readable
message in queries.

Limits: the log sink removes sensitive keys and complex values, replaces error text
with the Go error type, and refuses strings longer than 256 characters. Current
controller logs therefore carry neither Home Assistant status codes nor response bodies
nor error text; the `statusCode` field exists only in a reload helper that no running
controller calls. There is no "reconcile finished" record; duration comes from the
histogram.

### Events, alerts and dashboard

- Events are short-lived (~1 hour by default) and cover specific lifecycle steps; see
  [Events](events.md). A resource that reconciles without incident emits no event.
- Alerts in `config/observability/alerts.yaml`: not-ready, ready-unknown and degraded
  after 10 minutes; reconciling for 30 minutes is informational; a separate alert fires
  when condition telemetry is missing. Domain alerts cover a high reconcile error ratio,
  sustained Home Assistant API failures (5xx/network/timeout), a Home Assistant instance
  that is not ready, a declared YAML integration absent from the running instance, and repeated
  reload failures. The `for` windows are starting values to tune, not service-level
  objectives.
- The dashboard in `config/observability/dashboard.json` shows condition state only.
  It has no reconcile or Home Assistant call panels; use the queries above for those.
- The rules and the dashboard are optional artifacts. They are not installed by the
  chart automatically, so their existence in this repository does not prove they run in
  your cluster. The chart exposes metrics only with `metrics.enabled=true`.

## Limits of this page

- It reports what exists today. It does not add a signal, and a `gap` is not a promise
  that a signal will be added.
- Reconcile metrics are per process: a restart resets them, and with more than one
  replica each replica reports its own. `leader_election_master_status` tells you which
  replica is actually reconciling; correlate it with the Lease holder
  `a26346d9.homeassistant.io` and ready endpoints. Missing scrapes or an
  unsynchronized observer are not healthy.
- Home Assistant call metrics carry only closed labels: `controller`, `operation`,
  `result` and `status_class`. They do not carry a URL, response body, raw status code or
  error text, so the exact rejected field comes from `status.conditions` and the log.
- A call made outside a reconcile context appears under `controller="unknown"`. That is
  diagnostic traffic or a missing context, not a controller you can page.
- Condition metrics come from `status.conditions` in the manager cache, refreshed every
  15 seconds. A very recent change may not be visible yet; `observer_synced` tells you
  whether the snapshot is complete. The same snapshot supplies
  `homeassistant_operator_managed_resources`,
  `homeassistant_operator_homeassistant_ready` and
  `homeassistant_operator_ha_integration_loaded`; an unsynchronized snapshot publishes
  none of them.
- `WATCH_NAMESPACES` scopes every condition, readiness and integration-loading series; a
  resource outside the watched namespaces has no series at all.
- `homeassistant_operator_ha_integration_loaded` derives from
  `status.integrationObservation`, the current generated `configuration.yaml` hash, the
  serving pod UID, the running `home-assistant` container ID and a successful
  `GET /api/config` observation while Home Assistant was `RUNNING`. A `0` is a
  desired-versus-running difference: the configuration may still be pending a
  reload/restart (including when `autoReload` is disabled), or setup may have failed.
  Its `integration` label only covers top-level YAML domains (at most 64 domains, each
  at most 64 bytes; larger declarations make the observation unavailable); includes,
  packages and config-entry-only integrations are outside its scope. On Home Assistant
  2026.8+ a
  literal `http:` mapping delivered through the API is omitted from
  `configuration.yaml`, so `http` is not represented by this metric; when the operator
  uses `http: !include http.yaml`, the section remains in the file and the observer may
  publish an `http` series.
- Reload coverage is narrow. Only a configuration reload calls Home Assistant's core
  reload; automations, scenes and scripts are written through the config API and report
  `ReloadReady` for the write. This page does not claim that every component is reloaded
  through Home Assistant's reload API.

## See also

- [Status conditions](conditions.md) — every condition type, reason and message.
- [The reconciliation model](../explanation/reconciliation-model.md) — why waiting is not
  a failure, and how each resource reaches Home Assistant.
- [Hot reload versus restart](../explanation/reload-vs-restart.md) — what the operator
  reloads and what it writes.

## Keeping this page current

The inventory and the answers change when a controller is added, removed or renamed,
when a condition reason changes, or when a new signal is proposed. The contributor
procedure in [Contributing](../development/contributing.md#operational-signals)
requires every new metric, log event, panel and alert to name at least one question
from this page and explain how it helps answer it. If a needed question does not exist,
it is added here first.

To check the inventory against the code:

```bash
rg -n 'SetupWithManager|NewControllerManagedBy' cmd internal/controller
go test ./internal/controller/ -run 'TestOperationalMap|TestConditionObserverCoversEveryRegisteredController' -count=1
```

The first command is the manual review the [contributing guide](../development/contributing.md#operational-signals)
asks for: a match is a candidate, not proof. The second is the drift guard: it reads the
registrations in the operator entry point and the metric names in the controller package,
then fails if this page is missing a controller row, a question, a matching status or a
metric name. The documentation workflow runs it directly and the test workflow runs it as
part of the unit suite, so a code change that renames a controller or a metric cannot
leave the reference silently wrong. It checks structure, not prose — whether an answer is
still true remains a review decision.
