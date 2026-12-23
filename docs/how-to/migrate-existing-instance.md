# How to migrate an existing Home Assistant instance

*How-to — prepare, execute, verify, and manually hand over an experimental
migration in a trusted homelab.*

> [!WARNING]
> This workflow is experimental. The supplied CLI supports the approval and
> verification steps documented below. It does **not** stop the source, start
> it again, or switch Service, Ingress, or Gateway traffic for you.

> [!IMPORTANT]
> The homelab verification transport uses unencrypted HTTP inside a trusted
> cluster and does not provide mutual TLS, cryptographic client authentication,
> or confidentiality. Cluster nodes and network administrators can observe
> traffic. Do not use this profile in a shared or untrusted cluster. Migration
> execution is default-off and must be explicitly enabled by the cluster
> administrator.

## Before you begin

- Create a **new**, empty `HomeAssistant` target in the destination namespace
  with `spec.alpha.migrationRestore.enabled: true` from its first apply. Record
  its name and UID; do not reuse or share the source PVC. Apply the target
  together with its required `HomeAssistantConfiguration` (the
  `migration-guide/target.yaml` sample contains both). Without it the target
  stays in the named `WaitingForConfiguration` state.
- When `watchNamespaces` restricts the operator, **create the namespace and
  apply the chart upgrade that adds it before creating migration resources in
  that namespace**. Resources created before the operator watches the namespace
  are invisible until a later upgrade.
- Do not let the ordinary controller create `<target>-data`. The migration owns
  the fresh PVC used for restore. If an empty PVC already exists, delete it and
  wait for deletion before proceeding; if it contains data, create a new target
  instead.
- Store the source token, target verification token and recovery key in separate Kubernetes Secrets. Do
  not put either value in a URL, manifest, status, report, or log. The source
  Secret key is `token`; the recovery-key Secret key is `key`.
- Create the long-lived tokens (`source` and `target verification`) through the
  Home Assistant **WebSocket** command
  `auth/long_lived_access_token`. The REST endpoint
  `/auth/long_lived_access_token` does not exist. Create the target
  verification token in the **source** instance before the backup so it
  survives restoration. Store it in `ha-target-verification-token` under key
  `token`, and refer to it in `targetVerificationSecret` in the input. It must
  not be the source-token Secret. Create the Secrets from protected local
  files, not command arguments:

  ```sh
  SOURCE_TOKEN_FILE=path/to/source-token
  RECOVERY_KEY_FILE=path/to/recovery-key
  TARGET_TOKEN_FILE=path/to/target-token
  kubectl -n home create secret generic ha-source-token --from-file="token=$SOURCE_TOKEN_FILE"
  kubectl -n home create secret generic ha-recovery-key --from-file="key=$RECOVERY_KEY_FILE"
  kubectl -n home create secret generic ha-target-verification-token --from-file="token=$TARGET_TOKEN_FILE"
  ```
- Configure the source backup before approval. The operator requires a protected
  backup agent, a non-empty agent list, and a backup password equal to the
  recovery key. A plain `backup/config/update` with a password alone can return
  `agents: {}`; set the agent protection explicitly through the WebSocket
  command:

  ```text
  backup/config/update:
    {"password": "<recovery-key>", "agent_ids": ["backup.local"],
     "agents": {"backup.local": {"protected": true}}}
  ```

  Verify with `backup/config/info` that the selected agent reports
  `protected: true` before approving `backup`.
- Plan manual traffic cutover and rollback. Keep the source stopped while
  validating a restored target.
- Install the operator and CRDs in the intended cluster. In the Helm values,
  explicitly enable `migration.execution.enabled` and configure sufficient
  `migration.execution.archiveSize`; execution is disabled by default.
  For the supplied single-account worker example, set
  `migration.execution.serviceAccount=migration-worker`. The chart's default
  `migration-worker-backup` instead also selects `migration-worker-upload` and
  `migration-worker-restore`, which must each exist and have suitable access.
- The operator needs only read access to a `Deployment` source; the chart adds
  that permission with the migration storage-reader role when execution is
  enabled. No manual Role is required.
- Approval identity is checked by the admission webhook. A ServiceAccount named
  `migration-cli` is allowed by default. To approve with a normal kubectl
  user or group, the administrator must explicitly set
  `migration.execution.cliUsers` or `migration.execution.cliGroups` (equivalent
  to `MIGRATION_CLI_USERS` / `MIGRATION_CLI_GROUPS`). Kubernetes RBAC **and**
  this admission opt-in are both required; RBAC alone is not sufficient.

Use the packaged Linux CLI from the **same release tag** as the operator; it
needs no Go installation. Download the asset for your architecture
(`ha-operator-migrate_<version>_linux_amd64` or `..._arm64`), verify it against
the signed `checksums.txt` as described in
[Verify signed releases](verify-signed-releases.md), and place it on `PATH`.
Set the standard `KUBECONFIG` environment variable (or rely on the active
kubectl context) so the CLI, `kubectl`, and the examples target the same
cluster. Each cluster-reading CLI invocation also accepts its own
`--kubeconfig` and `--context` flags; explicit flags win over the active
context, and selections do not carry over between commands.
For a local development build:

```sh
go build -o ./bin/ha-operator-migrate ./cmd/migrate
./bin/ha-operator-migrate version --output json
```

The remaining commands use `./bin/ha-operator-migrate`.
For a downloaded or locally packaged CLI, place the executable at that path
instead of building it, for example `mkdir -p bin` followed by
`cp <PATH-TO-PACKAGED-CLI> bin/ha-operator-migrate`.

## 1. Scan the source

```sh
./bin/ha-operator-migrate scan \
  --kubeconfig "$MIGRATION_KUBECONFIG" --context "$MIGRATION_CONTEXT" \
  --source-url https://ha-source.example \
  --source-token-secret ha-source-token \
  --namespace home \
  --target ha-new > migration-report.json
```

The scan is read-only: it does not write to Home Assistant or Kubernetes.
Inspect the report ID and every classification before proceeding.

## 2. Confirm network reachability and prepare execution input

The source endpoint must be reachable from both the CLI host and the migration
workers. It must be HTTP(S) without embedded credentials, query parameters, or
fragments. Put source and recovery credentials in separate local Kubernetes
Secrets; do not put their values in `migration-input.yaml`.

Start from the supplied samples. These paths assume you unpacked the guide
beside the CLI; in a repository checkout use `config/samples/migration/`
instead of `migration-guide/`:

Before applying the sample RBAC files, replace all `<...>` values in local
copies. Use the actual namespace, operation name, target Home Assistant name,
Secret names and archive PVC;
the worker Role allows ConfigMap writes because receipt names are generated.
It is for the trusted homelab profile, not a shared/untrusted namespace.
The CLI sample also grants cluster-scoped preflight access to PersistentVolumes,
StorageClasses, and SelfSubjectAccessReviews; applying it requires a cluster
administrator's approval.

```sh
cp migration-guide/cli-rbac.yaml cli-rbac.yaml
cp migration-guide/worker-rbac.yaml worker-rbac.yaml
# Edit the copies and replace every placeholder before continuing.
kubectl apply -f migration-guide/target.yaml
kubectl apply -f cli-rbac.yaml
kubectl apply -f worker-rbac.yaml
cp migration-guide/migration-input.yaml migration-input.yaml
```

Ensure the operator can read the specified source workload and its Pods.
Review source workload, archive PVC, and
verification selectors. The CLI reads workload UID and verification digests
from authoritative sources; it does not create verification data in HA.
Verification selectors must exist in the right registry: `EntityRegistryIdentity`
and `TodoItems` select entity-registry entries, while `IntegrationEntryIdentity`
selects a config-entry ID. `zone.home` is a state, not a registry entity, and is
rejected. If a selector is not found, the CLI names the failing value and, when
the registry is readable, lists available identifiers of the correct type.
Re-run `scan` after any source change: the report ID and verification digests
change, and `import --report-id` must match the new report exactly.

If the cluster has zero or multiple default StorageClasses, set
`archiveStorage.storageClassName` in `migration-input.yaml` (the shipped sample
contains a commented example) or pre-create the archive PVC with the intended
class and owner reference. Preflight never guesses between multiple defaults,
and a bound PVC still must prove ownership, capacity and separation from source
volumes.

## 3. Create the paused migration operation

```sh
./bin/ha-operator-migrate import \
  --kubeconfig "$MIGRATION_KUBECONFIG" --context "$MIGRATION_CONTEXT" \
  --report migration-report.json \
  --report-id sha256:... \
  --namespace home \
  --target ha-new \
  --name ha-existing-migration \
  --source-token-secret ha-source-token \
  --recovery-key-secret ha-recovery-key \
  --execution-config migration-input.yaml \
  --confirm
```

The command stores Secret *references*, never values. Inspect the operation
without serialising Secrets:

```sh
kubectl -n home get homeassistantmigration ha-existing-migration -o yaml
```

## 4. Inspect read-only preflight

```sh
./bin/ha-operator-migrate preflight \
  --kubeconfig "$MIGRATION_KUBECONFIG" --context "$MIGRATION_CONTEXT" \
  --namespace home \
  --name ha-existing-migration \
  --output json
```

This command is read-only. Missing or stale preflight evidence is reported as
not ready; it never creates a backup, starts a worker, or changes HA.
Review the individual `controllerChecks` and `freshChecks`, including their
reason and remediation. Before backup, `archive-profile` can be `Unknown`
with `ArchivePending`: no archive exists to validate yet. An unconfirmed backup
creation command is reported separately as `Unknown`; configuration reads do
not prove that command is available. Other required unknown checks block their
stage. The current implementation does not yet fully observe target restore
capability for newer versions; do not treat a preflight result as a guarantee
that restore will work.

## 5. Approve and observe each execution stage

Before each approval, check the current operation:

```sh
./bin/ha-operator-migrate status \
  --kubeconfig "$MIGRATION_KUBECONFIG" --context "$MIGRATION_CONTEXT" \
  --namespace home \
  --name ha-existing-migration \
  --output json
```

`nextActions` contains action IDs, not `approve --stage` values:

| Action ID | What to do |
| --- | --- |
| `approve-backup` | Approve the required `backup-settings-stable` and `backup` stages. |
| `stop-source-and-approve-restore` | Stop the source, then approve `source-stop` and `restore`. |
| `stop-source` | Stop the source and verify its Pods have terminated. |
| `approve-resume` | Approve `resume` after verification. |
| `confirm-manual-cutover` | Perform manual cutover, then approve `manual-cutover`. |
| `inspect-status`, `repair-preflight`, `resolve-or-abort` | Inspect status and address the reported cause; do not force progress. |

Each approval command rereads current bindings before writing its approval;
do not edit approvals in the CR directly.
After backup approval, wait for `BackupReady`. Then stop the source with the
workload owner's tooling and confirm that all source Pods have terminated
before approving source-stop and restore. If a stage is blocked, inspect its
status and correct the reported cause; never remove evidence to force a retry.

```sh
# Optionally save and review a preview with --stage ID --out <REVIEW-FILE>.
# The following commands approve directly:
./bin/ha-operator-migrate approve --namespace home --name ha-existing-migration \
  --kubeconfig "$MIGRATION_KUBECONFIG" --context "$MIGRATION_CONTEXT" \
  --stage backup-settings-stable --confirm
./bin/ha-operator-migrate approve --namespace home --name ha-existing-migration \
  --kubeconfig "$MIGRATION_KUBECONFIG" --context "$MIGRATION_CONTEXT" \
  --stage backup --confirm --acknowledge-unconfirmed-backup-command

# Stop the source yourself only when status asks for source-stop, then approve:
./bin/ha-operator-migrate approve --namespace home --name ha-existing-migration \
  --kubeconfig "$MIGRATION_KUBECONFIG" --context "$MIGRATION_CONTEXT" \
  --stage source-stop --confirm

./bin/ha-operator-migrate approve --namespace home --name ha-existing-migration \
  --kubeconfig "$MIGRATION_KUBECONFIG" --context "$MIGRATION_CONTEXT" \
  --stage restore --confirm
```

The controller performs backup, upload, and restore only after their bound
approvals. It requires a freshly owned target PVC and final proof that the
source is stopped before upload/restore. Never delete a Job, receipt, archive,
or PVC to force progress.

The acknowledgement permits at most one backup dispatch despite the
unconfirmed command availability; it does not turn that check into `Pass` or
approve other unknown conditions. If the response is lost, the backup may have
been created. Do not retry automatically or infer provenance from a backup's
name, timestamp, or matching settings. The current recovery implementation
requires the original accepted dispatch receipt before it can validate an
archive; an indicated ID alone cannot establish that receipt. Retain the
operation and its evidence and consult an administrator.

## 6. Verify, resume, and manually cut over

After the controller reports verification, read the published result:

```sh
./bin/ha-operator-migrate verify \
  --kubeconfig "$MIGRATION_KUBECONFIG" --context "$MIGRATION_CONTEXT" \
  --namespace home \
  --name ha-existing-migration \
  --output json
```

`verify` reads the controller's typed observation; it does not connect to the
target's port 8123 and does not create approval. Inspect the target yourself,
then approve `resume` using the actual result digest bound by the controller:

```sh
./bin/ha-operator-migrate approve --namespace home --name ha-existing-migration \
  --kubeconfig "$MIGRATION_KUBECONFIG" --context "$MIGRATION_CONTEXT" \
  --stage resume --confirm
```

Perform traffic cutover yourself only after the target has been validated.
Then record that human action separately:

```sh
./bin/ha-operator-migrate approve --namespace home --name ha-existing-migration \
  --kubeconfig "$MIGRATION_KUBECONFIG" --context "$MIGRATION_CONTEXT" \
  --stage manual-cutover --confirm
```

`resume` is not cutover, and a ready Pod or successful HTTP response is not
completion evidence. `Completed` requires both bound approvals.

For an independent trial report, write the allowlisted diagnostics document.
It contains protocol phases, reason codes, check results and local pseudonyms;
it never contains Secret values, source addresses, archive content or raw HA
data. The pseudonym mapping exists only while the command runs:

```sh
./bin/ha-operator-migrate diagnostics --namespace home \
  --kubeconfig "$MIGRATION_KUBECONFIG" --context "$MIGRATION_CONTEXT" \
  --name ha-existing-migration --out diagnostics.json
```

## 7. Review imported resources

Imported resources start paused. To resume an imported floor, first find it:

```sh
kubectl -n home get homeassistantfloors -o json | \
  jq -r '.items[] | select(.metadata.annotations["ha.homeassistant.io/migration-imported"] == "true") | .metadata.name'
```

After its declaration matches the source object, remove only the
`ha.homeassistant.io/migration-paused` annotation; retain its other migration
identity annotations:

```sh
kubectl -n home annotate homeassistantfloor <floor-name> \
  ha.homeassistant.io/migration-paused-
```

The operator then performs a read-only identity and canonical-field comparison;
it does not enable normal synchronisation or deletion.

Conflicts and unsupported objects need manual handling. Removing an imported
resource does not delete the corresponding object in Home Assistant.

## Scope and deferred integrations

Set archive PVC and descriptor names, the source workload selector, and a
non-secret verification set in `migration-input.yaml`. The CLI resolves the
workload UID and verification digests; do not add them manually to the input
file or edit the accepted operation to replace them.

Do not create execution approvals manually. This guide supports the bounded
backup/restore flow above, but it does not automate source stopping, traffic
cutover, rollback, or a new attempt after an unknown external outcome.
If preflight is blocked, repair the named Kubernetes/credential/isolation
condition and rerun the read-only command. For field details and the execution
protocol, use the generated
[`HomeAssistantMigration` API reference](../reference/api.md#homeassistantmigrationspec).

The packaged CLI E2E runner and diagnostic export are included in local MVP
validation. Backup-outcome observation and the full acceptance matrix remain
experimental. The CLI is attached to every tagged release,
including prereleases, with signed checksums for both Linux architectures.
No independent user trial or migration of a user's installation is implied.

## Cancel safely

Request cancellation through the CLI:

```sh
./bin/ha-operator-migrate cancel \
  --kubeconfig "$MIGRATION_KUBECONFIG" --context "$MIGRATION_CONTEXT" \
  --namespace home \
  --name ha-existing-migration \
  --confirm
```

Cancellation prevents new stages. The controller stops local Jobs and waits for
their Pods to disappear before releasing its finaliser. It cannot undo a
request already accepted by Home Assistant.

Do not delete receipts, archives, or worker resources to force a retry. If an
accepted request has an unknown outcome, resolve it with bound evidence or
explicitly abort it. After local work ends, delete the migration operation to
start cleanup; its owned resources are then garbage-collected. Setting
`spec.cancelRequested: true` alone does not start garbage collection.

## Unknown outcome and manual return

If `status` reports `Unknown`, do not rerun backup, upload, or restore. Inspect
the existing operation and preserve its receipts. Prefer checking the original
attempt (path B) before deciding whether a separate new attempt (path A) is
necessary.

### Path B: observe the original attempt

The CLI does not search Home Assistant for an ID. If you can read the original
operation and its worker receipt, extract the candidate recorded in an
`Accepted` receipt as follows (`jq` is required):

```sh
REQUEST_ID="$(kubectl --kubeconfig "$MIGRATION_KUBECONFIG" --context "$MIGRATION_CONTEXT" \
  -n home get homeassistantmigration ha-existing-migration -o json |
  jq -r '.spec.executionRequests[]? | select(.stage == "backup") | .requestID')"
test -n "$REQUEST_ID" || { echo "No backup request; stop and inspect status" >&2; exit 1; }
RECEIPT_SUFFIX="$(printf '%s' "${REQUEST_ID#sha256:}" | cut -c1-40)"
BACKUP_ID="$(kubectl --kubeconfig "$MIGRATION_KUBECONFIG" --context "$MIGRATION_CONTEXT" \
  -n home get configmap "migration-receipt-$RECEIPT_SUFFIX" -o json |
  jq -r '.data["receipt.json"] | fromjson | select(.phase == "Accepted") | .jobID // empty')"
test -n "$BACKUP_ID" || { echo "No accepted receipt ID; outcome remains Unknown" >&2; exit 1; }
```

The operator still checks receipt ownership and all bindings: this command
extracts a candidate, not independent proof. A missing `Accepted` receipt or ID
cannot be repaired by choosing a similar backup from inventory. If you have a
candidate, request a read-only observation:

```sh
./bin/ha-operator-migrate backup-outcome observe \
  --kubeconfig "$MIGRATION_KUBECONFIG" --context "$MIGRATION_CONTEXT" \
  --namespace home --name ha-existing-migration --backup-id "$BACKUP_ID"
```

The CLI does not find the ID for you. The indicated ID, backup name, timestamp,
and matching settings alone do not prove which request created a backup. The
command requires a matching durable `Accepted` receipt from the original
dispatch, the original source bindings, and the pinned credentials. Without
them it reports `Unknown` and does not create an observation request.

If the output says `ConfirmationRequired`, repeat the command with `--confirm`
to request a read-only observation. `ObservationRequested` is not a verified
backup or permission to restore: the operator must still re-read the source,
validate the archive and its evidence, and pass the normal restore checks. A
lost response can be resolved by repeating the same observation command; it
does not send another backup.

The older experimental `ObserveExternalResult` mechanism accepts a
user-supplied hint for observation; the hint or an immutable object created from
it is not proof of provenance. The `backup-outcome observe` workflow above
requires the original bound `Accepted` receipt before it records its hint.

### Path A: acknowledge a separate new attempt

A separate new attempt can result in two backups, concurrent work, additional
storage use, and retention effects. If you accept those risks, first create a
separate migration operation for the same source and target, with a different
archive PVC and descriptor. Before approving its backup, review the warning:

```sh
./bin/ha-operator-migrate backup-outcome retry \
  --kubeconfig "$MIGRATION_KUBECONFIG" --context "$MIGRATION_CONTEXT" \
  --namespace home --name ha-existing-migration --new-name "$NEW_MIGRATION"
```

To record the separate risk decision, repeat with `--confirm` and
`--acknowledge-duplicate-risk`. This records consent only: it does not start a
backup or replace fresh preflight and backup approvals for the new operation.
Do not remove the old operation or its evidence to force a retry.

Before starting the source again,
stop the target and confirm its data remains available. Neither cancel nor
abort performs automatic rollback, deletes source data, or changes traffic
routing.
