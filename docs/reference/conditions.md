# Status conditions

*Reference — every condition the operator sets, and what each `reason` means. Look things up here; it does not teach.*

Conditions follow the Kubernetes convention: `type`, `status`, `reason`,
`message` and `lastTransitionTime`, with `reason` in PascalCase. Read them with:

```sh
kubectl get homeassistant home -o jsonpath='{.status.conditions}' | jq
```

A condition with `status: False` is not necessarily an error. Most of the
reasons below describe a resource that is **waiting** for something and will
retry on its own — see
[the reconciliation model](../explanation/reconciliation-model.md) for why the
operator waits rather than failing.

Reasons that appear on more than one resource mean the same thing everywhere:

| Reason | Meaning |
|--------|---------|
| `TokenNotAvailable` | The instance's API token Secret does not exist yet. Transient: the operator retries. |
| `HANotReady` / `HomeAssistantNotReady` | The referenced Home Assistant is not serving yet. Transient. |
| `ReconciliationFailed` | A genuine failure while reconciling. The `message` carries the detail. |

## `Reconciling` and `Degraded`

Every managed kind reports `Ready`. Where the lifecycle can distinguish them,
the operator also reports:

| Condition | Meaning |
|-----------|---------|
| `Reconciling=True` | The controller is actively working or waiting for a dependency (Home Assistant, token, another CR, approval). It is **not** a failure and clears to `False` on success. Reason is the stable `Reconciling` while active, `AsExpected` when idle. |
| `Degraded=True` | An impairment that needs attention, only where the resource model distinguishes one: credential health on `HomeAssistant`, a failed repository install, or a blocked migration. Waiting alone never sets it. |

`Ready=False` with a waiting reason (`HANotReady`, `TokenNotAvailable`,
`DependencyPending`, …) is paired with `Reconciling=True`. A hard failure is
`Ready=False` with `Reconciling=False` and a specific `reason`. `Unknown` is
reserved for unconfirmed state and is never treated as success.

## HomeAssistant

### `Ready`

| Reason | Meaning |
|--------|---------|
| `StatefulSetReady` | Home Assistant is running |
| `StatefulSetNotReady` | The pod exists but is not serving yet |
| `Pending` | Child resources are still being created |
| `WaitingForConfiguration` | No `HomeAssistantConfiguration` names this instance. Transient — apply one, in any order. |
| `ReconciliationFailed` | See `message` |

### `BootstrapReady`

| Reason | Meaning |
|--------|---------|
| `BootstrapCompleted` | Admin user created and API token stored |
| `BootstrapInProgress` | Onboarding is under way |
| `BootstrapAlreadyDone` | Home Assistant was already onboarded; the operator adopted it |
| `HomeAssistantNotReady` | Waiting for Home Assistant to answer |
| `MissingCredentials` | The Secret named in `spec.bootstrap.credentials` is missing or incomplete |
| `LoginRecoveryFailed` | Onboarding was already done and the given credentials did not work |
| `BootstrapFailed` | See `message` |

### `OperatorCredentialReady` and `Degraded`

Dedicated mode reports credential health separately from onboarding and pod
readiness. `OperatorCredentialReady=True` uses `Verified`;
`Degraded=False` uses `AsExpected`.

| Reason | Meaning |
|--------|---------|
| `CredentialMissing` | Managed token Secret is missing; restore it or explicitly request recovery |
| `CredentialMalformed` | Token data, metadata, type, or owner reference is invalid; unrelated Secrets are never overwritten |
| `CredentialRejected` | Home Assistant rejected the runtime token, or the token identifies a different user or the human owner |
| `SecretAccessDenied` | Required managed-namespace Secret access is denied |
| `RequiresElevatedRole` | The token identifies the dedicated user but that user lacks the required administrator role |
| `RecoveryFailed` | Recovery failed or was interrupted; repair prerequisites and submit a new request ID |
| `LegacyCredentialMissing` | Migration source token Secret is missing; restore it in the HomeAssistant namespace |
| `LegacyCredentialMalformed` | Migration source Secret is not Opaque, lacks a usable token, or collides with the target |
| `LegacyCredentialRejected` | Migration source token is rejected or identifies the dedicated identity instead of the existing administrator |
| `LegacyCredentialRequiresAdmin` | Migration source token lacks Home Assistant administrator permissions |
| `MigrationFailed` | Dedicated account provisioning with the verified legacy token failed; check permissions and provisioning checkpoints |
| `HomeAssistantUnavailable` | Availability wait with bounded retry, not credential degradation or authorization to recover |

Credential failures set `Degraded=True`. See
[explicit recovery](../how-to/recover-operator-credential.md).

### `IntegrationsReady`

Reports whether the top-level integration domains declared in the generated
`configuration.yaml` are present in the running instance's `GET /api/config`
`components` list. This is a **desired-versus-running comparison**, not proof
that setup was attempted or failed: a newly declared domain can be absent while
a reload or restart is still pending (including with `autoReload` disabled or a
rollout in progress), or after its setup failed. It is separate from `Ready`
and `Degraded`.

| Reason | Meaning |
|--------|---------|
| `IntegrationsLoaded` | Every declared top-level domain is present in `components` |
| `NoIntegrationsDeclared` | `configuration.yaml` has no top-level integration domains |
| `DeclaredIntegrationNotRunning` | One or more declared domains are absent from the running instance; `message` lists them (bounded in length; the complete list is in `status.integrationObservation.missing`) |
| `ObservationUnavailable` | Home Assistant is not ready or running, `GET /api/config` failed, the serving pod is unavailable, the generated configuration could not be read or parsed, or it exceeds the 64-domain / 64-byte-domain-name observation bounds |
| `TokenNotAvailable` | The API token Secret is not available; the command is retried |

`status.integrationObservation` stores the bounded last successful comparison:
the configuration hash, declared domains, missing domains, observed serving pod
UID, running `home-assistant` container ID and observed HomeAssistant
generation. It is cleared on unavailable or uncertain states and during
ban-recovery restart/recovery detection. A changed `configuration.yaml` hash,
replaced serving pod UID, changed container ID, missing pod or container
restart invalidates the stored observation until the next successful check; the
metrics observer withholds stale results across pod replacement, liveness
container restarts and operator restarts. When `Ready` is current-generation and
an `IntegrationsReady` projection exists, an invalid observation exposes that
projected condition as `Unknown` in the generic condition metric until the
observation is valid again; if `Ready` is missing or stale only the synthetic
`Ready=unknown` projection is emitted. Pod status changes also trigger a
HomeAssistant reconcile so the stored condition is refreshed. At most 64
top-level domains and 64 bytes per domain name are retained; configurations
outside these bounds make the observation unavailable. This is the source for
the `homeassistant_operator_ha_integration_loaded` gauge; no `0` is published
merely because Home Assistant or its API is unavailable.

### `BanRecoveryFailed`

Home Assistant can ban the operator's own IP after repeated failed logins. The
operator recovers by restarting the pod — see
[IP ban self-recovery](../explanation/reconciliation-model.md#ip-ban-self-recovery).

| Reason | Meaning |
|--------|---------|
| `RecoveryInProgress` | A self-unban restart has been triggered |
| `RestartLimitExceeded` | The rate limit was hit; manual intervention needed |

### `DevicesReady`

| Reason | Meaning |
|--------|---------|
| `NoDevicesDeclared` | `spec.alpha.devices` is empty — nothing to do |
| `DevicesMounted` | Every declared device was found and mounted |
| `DeviceUnavailable` | A declared device is not present on the node |

### `SchedulingReady`

| Reason | Meaning |
|--------|---------|
| `NoConstraintsDeclared` | `spec.scheduling` is empty — nothing to do |
| `Scheduled` | The pod was placed within the declared constraints |
| `Unschedulable` | No node satisfies the constraints |

### `BackupConfigured`

| Reason | Meaning |
|--------|---------|
| `BackupConfigured` | Schedule applied in Home Assistant |
| `BackupConfigFailed` | Home Assistant rejected the backup configuration |
| `TokenNotAvailable` | Waiting for the API token |
| `Unmanaged` | The operator reads backup state but does not change HA's backup configuration. |
| `AgentUnavailable` | A requested backup destination is not currently advertised by Home Assistant. |
| `Unsupported` | This Home Assistant version does not provide the native backup command. |
| `PermissionDenied` | The runtime account cannot read or configure native backups. |
| `ObservationUnavailable` | The configuration or destination state could not be read safely. |

### `BackupObservationReady` and `BackupKeyProtected`

Backup configuration, the last observed backup result, and key protection are
independent. A configured schedule is not proof that a backup completed.

`BackupRequestReady` separately reports whether the one-shot request was
recorded or why it could not be processed, including `InvalidRequest`,
`InvalidReceipt`, `RequestInProgress`, `AgentUnavailable`, and
`ObservationUnavailable`. An `Observed` request is not proof of backup success.

| Condition | Reason | Meaning |
|-----------|--------|---------|
| `BackupObservationReady` | `Observed` | Home Assistant backup information was read. |
| `BackupObservationReady` | `ObservationUnavailable` | The operator cannot currently read backup information; old observations are not fresh proof. |
| `BackupObservationReady` | `AgentReadError` | One or more backup destinations could not be read; this does not establish that a backup failed. |
| `BackupKeyProtected` | `Protected` | The current observed encryption key was stored in the retained Secret. |
| `BackupKeyProtected` | `EncryptionNotEnabled` | Home Assistant did not expose an encryption key. |
| `BackupKeyProtected` | `SecretWriteFailed` | The observed key could not be safely retained. |

`status.backup` is bounded observation rather than backup history. Its
`lastAttempt.outcome` is `Running`, `Succeeded`, `Failed`, or `Unknown`.
`Succeeded` requires archive metadata covering every configured destination;
an accepted request, active upload, archive without destination metadata, or
the native automatic-completion marker alone is not a success. `Unknown` means
the operator lacks enough evidence, including when an accepted request has not
resolved after 15 minutes. A later native archive observation can resolve it
without sending the request again.

`lastSuccessfulBackupTime` is the archive's native `date`, not an upload
completion time. It is retained across newer failures and stale reads, but is
not fresh proof while `BackupObservationReady=False`.

### `CertManagerAvailable`

| Reason | Meaning |
|--------|---------|
| `CertManagerInstalled` | cert-manager CRDs were found on the cluster |
| `CertManagerNotInstalled` | cert-manager is absent. Not an error: exposure keeps working over HTTP and certificates appear once cert-manager is installed. |

### `ExposureReady`

| Reason | Meaning |
|--------|---------|
| `ExposureReady` | Ingress or Gateway resources are reconciled |

## HomeAssistantConfiguration

### `Ready`

| Reason | Meaning |
|--------|---------|
| `ConfigurationGenerated` | `configuration.yaml` was generated and applied |
| `InvalidConfiguration` | The supplied YAML could not be parsed |
| `ReloadFailed` | Home Assistant refused the reload |
| `ReconciliationFailed` | See `message` |

### `HTTPConfigReady`

Applies only on Home Assistant 2026.8 and newer, where the `http:` section is
managed through Home Assistant's API instead of `configuration.yaml`.

| Reason | Meaning |
|--------|---------|
| `Applied` | The HTTP configuration was written through the API |
| `ManagedInYaml` | This Home Assistant predates the API; the `http:` section stays in `configuration.yaml` |
| `WaitingForHomeAssistant` | Cannot tell yet which path applies. Transient. |
| `Rejected` | Home Assistant rejected the pending change; the operator cleared it |
| `ForeignPendingChange` | Someone else has a pending HTTP change; the operator will not promote it |
| `UnreadableSection` | The `http:` section uses `!include` and cannot be read |

## HomeAssistantSecrets

### `Ready`

| Reason | Meaning |
|--------|---------|
| `SecretsGenerated` | `secrets.yaml` was composed and applied |
| `InvalidConfiguration` | A referenced Secret or key is missing |
| `ReconciliationFailed` | See `message` |

## HomeAssistantAutomation / HomeAssistantScene / HomeAssistantScript

Both conditions are set on all three resources.

### `Ready`

| Reason | Meaning |
|--------|---------|
| `AutomationGenerated` / `SceneGenerated` / `ScriptGenerated` | Accepted by Home Assistant |
| `InvalidAutomation` / `InvalidScript` | Home Assistant rejected the definition |
| `HANotReady` | Waiting for the referenced Home Assistant |
| `TokenNotAvailable` | Waiting for the API token |
| `ReconciliationFailed` | See `message` |

### `ReloadReady`

| Reason | Meaning |
|--------|---------|
| `ReloadSuccessful` | Home Assistant picked the change up without a restart |
| `TokenNotAvailable` | Waiting for the API token |

If the reload attempts are exhausted, reconciliation does **not** fail: the
change is already stored and will take effect the next time Home Assistant
starts.

## HomeAssistantIntegration

### `Ready`

| Reason | Meaning |
|--------|---------|
| `IntegrationConfigured` | The config flow completed and an entry was created |
| `AlreadyConfigured` | The integration already existed; the operator adopted its entry without reconfiguring |
| `ConfigFlowFailed` | Home Assistant's config flow returned an error, or asked for a step the spec does not answer; `message` names the step. Also when an existing entry could not be opened for a change; the entry is kept |
| `ReconfigureRejected` | Home Assistant received a change to an existing entry and did not apply it, for example because the values belong to a different device. The entry keeps its previous configuration |
| `ConfigFlowOutcomeUnknown` | A step was submitted but the result was not received: with `spec.steps` when creating an entry, and for every resource when changing one. The operator waits for a change to the spec or a referenced Secret |
| `AdoptionAmbiguous` | Only with `spec.steps`: several existing entries could be adopted, so none is |
| `AdoptedEntryKept` | Only with `spec.steps`: the configuration changed in a way that needs a new entry, but the operator did not create the existing one and leaves it as it is |
| `FileFieldInvalid` | A `fileSecretKeyRef` is set for a field that does not accept a file |
| `FileUploadFailed` | Home Assistant did not accept an uploaded file |
| `SecretResolutionFailed` | A Secret reference or `jsonValue` in `spec.configuration` or `spec.steps` could not be resolved |
| `TokenNotAvailable` | Waiting for the API token |
| `HANotReady` | Waiting for Home Assistant |

!!! note "`IntegrationReady` is gone"
    Older releases used an `IntegrationReady` condition type. It is now `Ready`,
    and the operator removes the old one when it sees it.

## HomeAssistantFloor / HomeAssistantLabel / HomeAssistantArea

### `Ready`

| Reason | Meaning |
|--------|---------|
| `FloorReady` / `LabelReady` / `AreaReady` | Created or updated in Home Assistant's registry |
| `FloorFailed` / `LabelFailed` / `AreaFailed` | The registry call failed; see `message` |
| `FloorNotFound` | (Areas only) The referenced floor name does not exist yet. Transient — apply order does not matter. |
| `TokenNotAvailable` | Waiting for the API token |
| `HANotReady` | Waiting for Home Assistant |

## HomeAssistantCommunityRepository

Stable (`v1`). `status.phase` carries the same information in a single field:
`Pending → Validating → Installing → Installed`, or `Failed`.

### `Ready`

| Reason | Meaning |
|--------|---------|
| `Validating` | Fetching the repository and checking its structure |
| `Installing` | Installation has started; waiting for category-specific materialization or activation |
| `Materializing` | Waiting for the replacement Home Assistant pod to copy an integration onto `/config` |
| `MaterializationFailed` | The integration init container failed to materialize the requested files. Kubernetes retries it automatically; see `message` for the last error. |
| `Installed` | Done, and `status.installedVersion` now reports this ref. For `plugin`/`theme`/`python_script`/`template` Home Assistant confirmed the reload. For `integration`, a Ready Home Assistant pod confirmed the exact repository configuration was materialized successfully. |
| `RepositoryUnreachable` | Fetching the source archive or looking up the pinned release failed, or a matching asset is still uploading; `status.nextRetryTime` records the default retry delay or a longer GitHub-requested delay |
| `CategoryMismatch` | The repository declares a different category than `spec.category` |
| `StructureInvalid` | The repository does not match the layout its category requires |
| `TargetConflict` | Another resource already installs the same target into this instance |
| `ActivationTimeout` | Files were written but the extension did not become active in time |
| `HomeAssistantNotReady` | Waiting for Home Assistant |

## HomeAssistantDashboard

`v1alpha1`. Dashboard configuration is stored in Home Assistant and identified
by `status.dashboardID` / `status.urlPath`; `status.sourceHash` detects drift.

### `Ready`

| Reason | Meaning |
|--------|---------|
| `DashboardConfigured` | The storage-mode dashboard exists and its config matches the desired content |
| `SourceInvalid` | `spec.inline` or the referenced ConfigMap key is not valid dashboard YAML |
| `HomeAssistantNotFound` | The referenced Home Assistant does not exist. Transient. |
| `TokenNotAvailable` | Waiting for the API token. Transient. |
| `HomeAssistantUnavailable` | Listing or reading dashboards failed. Retried. |
| `DashboardPathConflict` | Another dashboard already uses the requested `urlPath` |
| `DashboardNotFound` | A previously managed dashboard was deleted outside the operator |
| `WaitingForHomeAssistant` | The default dashboard was saved for the first time; waiting for the one restart that registers it. Transient. |
| `DashboardNotListed` | Home Assistant restarted but still does not list the default dashboard, for example because it is older than 2026.2. It is not restarted again. |
| `DashboardNotStorageManaged` | The dashboard is not in storage mode, so the operator must not overwrite it |
| `DashboardWriteFailed` | Creating/updating the dashboard or saving its config failed; see `message` |

Imported (`ha.homeassistant.io/migration-imported`) dashboards also carry
`MigrationAdoption` and stay `Ready=False` because normal synchronization is
disabled while adoption is read-only.

## HomeAssistantMigration

`v1alpha1`. Migration deliberately publishes both the existing `Progressing`
condition and the standard trio. `Ready` is derived from `status.phase`, never
from the mere existence of a receipt.

### `Ready`, `Reconciling`, `Degraded`

| `status.phase` | `Ready` | `Reconciling` | `Degraded` | Meaning |
|----------------|---------|---------------|------------|---------|
| `Completed` + `MigrationVerified` | `True` | `False` | `False` | Every stage was verified and both manual approvals bound the current digests |
| `AwaitingBackupApproval`, `AwaitingRestoreApproval`, `AwaitingSourceStop`, `AwaitingResumeApproval`, `AwaitingManualCutover`, `AwaitingVerification`, `BackupReady`, `ReadyToExecute`, `BackupInProgress`, `RestoreInProgress` | `False` | `True` | `False` | Normal progress or waiting; not a failure |
| `Blocked` | `False` | `False` | `True` | Inputs, approvals, evidence or isolation are invalid/unavailable; see `reason` |
| `Blocked` + `CancellationInProgress` | `False` | `True` | `False` | New work is blocked; local workers are still stopping |
| `Unknown` | `Unknown` | `False` | `False` | The external outcome cannot be confirmed. Never success. |
| anything else | `Unknown` | `False` | `False` | Unclassified phase; treated conservatively |

`Progressing` keeps its existing meaning and reasons (`AwaitingBackupApproval`,
`BackupExecutorUnavailable`, `OutcomeUnknown`, …). `Ready=Unknown` never means
failure, and `Ready=True` is emitted only for `Completed`/`MigrationVerified`.
Cancellation and abort set `Ready=False` with `Degraded=True` unless the stop is
still in progress.

### Migration adoption conditions

Imported resources (`HomeAssistantAutomation`, `HomeAssistantScene`,
`HomeAssistantScript`, `HomeAssistantFloor`, `HomeAssistantArea`,
`HomeAssistantLabel`, `HomeAssistantDashboard`, `HomeAssistantIntegration`) get a
`MigrationAdoption` condition from the read-only observer. It is independent of
`Ready`: adoption may be `Adopted` while `Ready=False` remains correct, because
ordinary synchronization is intentionally disabled for imported objects.
`ReloadReady` and other ordinary conditions are preserved.

## Metrics reference

The `homeassistant_operator_resource_condition` metric represents reported
conditions; `homeassistant_operator_resource_observer_synced` indicates whether
the snapshot is complete. Missing telemetry does not mean that resources are
healthy. Metric definitions and observation semantics are in the
[metrics reference](metrics.md#resource-conditions).

### Installing alerts and the dashboard

For setup, see [install alerts and the dashboard](../how-to/monitor-operator.md#install-alerts-and-the-dashboard).
The [operational questions reference](operational-questions.md#persistence-thresholds-and-what-is-not-an-slo)
describes the default alert windows.

### Helm exposure

See [monitor the operator](../how-to/monitor-operator.md) for metrics endpoint
and ServiceMonitor configuration, and [operator high availability](../how-to/operator-high-availability.md)
for the supported multi-replica profile.
