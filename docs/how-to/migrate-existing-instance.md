# Migrate an existing Home Assistant instance

*How-to — move an existing instance to an operator-managed instance in a trusted homelab.*

This guide uses a Home Assistant backup to move your data. You approve each
major step. You must stop the old instance and switch traffic yourself; the
operator does not automate source stopping, traffic cutover or rollback.

!!! warning "Experimental feature"
    Migration is disabled by default and is intended only for a trusted
    homelab. The verification connection inside the cluster is unencrypted and
    does not provide mutual TLS or confidentiality. Cluster nodes and network
    administrators can observe its traffic. Do not use this profile in a shared
    or untrusted cluster.

For the reasons behind these precautions, see
[How migration works](../explanation/migration.md).

## Before you begin

You need:

- A running source instance, a plan for stopping it, and a plan for switching
  traffic and rolling back manually. Keep the source stopped while checking the
  restored target.
- The operator and its CRDs installed in the destination cluster. Enable
  `migration.execution.enabled` and set `migration.execution.archiveSize` in
  the Helm values. For the worker sample below, also set
  `migration.execution.serviceAccount=migration-worker`.
- A destination namespace watched by the operator. If you use
  `watchNamespaces`, create the namespace and add it to the chart **before**
  creating the migration resources.
- A new target with its own storage. Never reuse the source PVC. The target's
  `<target>-data` PVC must not exist before migration. If it already contains
  data, use a different target; if it is empty, confirm it is safe to remove,
  delete it and wait for deletion.
- A Linux migration CLI from the same release as the operator. Download the
  `amd64` or `arm64` binary and guide, then
  [verify the signed release](verify-signed-releases.md).
- `kubectl` and `jq` on your machine, access to the destination cluster, and permission to apply the
  supplied RBAC, including cluster-scoped preflight permissions. Ask a cluster
  administrator if necessary.

The examples use namespace `home`, target `ha-new`, and migration
`ha-existing-migration`. Replace them consistently for your installation.
They assume the downloaded guide was unpacked as `migration-guide/` and the
verified CLI was placed at `./bin/ha-operator-migrate`. In a repository
checkout, use `config/samples/migration/` instead of `migration-guide/`.

Make sure `kubectl` and the CLI use the intended cluster. Both use the active
context or `KUBECONFIG`. The CLI also accepts `--kubeconfig` and `--context`
on each cluster-reading command; those flags apply only to that command.

```sh
kubectl config current-context
./bin/ha-operator-migrate version --output json
```

Check that the target Home Assistant version is qualified by this CLI and is
not older than the source. Version comparison alone does not guarantee that
the restore will work. See the [compatibility reference](../reference/compatibility.md).

## Prepare access and backups

Create two separate long-lived access tokens on the **source** instance: one
for reading the source, and one for verifying the restored target. The target
token must exist before the backup so that it is included in it. The Home
Assistant WebSocket command is `auth/long_lived_access_token`; there is no
equivalent `/auth/long_lived_access_token` REST endpoint.

Store the two tokens and the backup recovery key in three separate Secrets.
Use protected local files; do not put their contents in manifests, URLs, logs
or command arguments:

```sh
SOURCE_TOKEN_FILE=path/to/source-token
RECOVERY_KEY_FILE=path/to/recovery-key
TARGET_TOKEN_FILE=path/to/target-token
kubectl -n home create secret generic ha-source-token --from-file="token=$SOURCE_TOKEN_FILE"
kubectl -n home create secret generic ha-recovery-key --from-file="key=$RECOVERY_KEY_FILE"
kubectl -n home create secret generic ha-target-verification-token --from-file="token=$TARGET_TOKEN_FILE"
```

Configure the source backup to use a protected agent and the same password as
the recovery key. For `backup.local`, the WebSocket `backup/config/update`
request must include the password, `agent_ids` and protected agent settings:

```text
{"password": "<recovery-key>", "agent_ids": ["backup.local"],
 "agents": {"backup.local": {"protected": true}}}
```

Check with `backup/config/info` that the chosen agent reports
`protected: true`. Do not paste the real recovery key into a manifest or log.

<a id="2-confirm-network-reachability-and-prepare-execution-input"></a>
<a id="1-prepare-the-target-and-execution-input"></a>
## Prepare the target and execution input

The source must be reachable over HTTPS from your CLI host, the operator and
the migration workers. Each must trust the source certificate. Do not include
credentials, query parameters or fragments in the source URL.

Copy the supplied files. Edit `target.yaml` for the target name, namespace and
qualified Home Assistant version. The target must have
`spec.alpha.migrationRestore.enabled: true` from its first apply, and a
matching `HomeAssistantConfiguration`; the sample includes both.

Edit both RBAC files before applying them: replace every `<...>` placeholder
with the actual namespace, names and Secrets. The CLI sample grants permissions
to the `migration-cli` ServiceAccount, **not automatically to your current
kubectl user**. If you use an interactive user or group, change the subjects in
both CLI bindings and have the administrator allow that identity using
`migration.execution.cliUsers` or `migration.execution.cliGroups`. Both RBAC
and admission permission are required for approvals.

```sh
cp migration-guide/cli-rbac.yaml cli-rbac.yaml
cp migration-guide/worker-rbac.yaml worker-rbac.yaml
cp migration-guide/target.yaml target.yaml
# Edit all three files before applying them.
kubectl apply -f target.yaml
kubectl apply -f cli-rbac.yaml
kubectl apply -f worker-rbac.yaml
cp migration-guide/migration-input.yaml migration-input.yaml
```

If the target reports `WaitingForConfiguration`, check that the matching
`HomeAssistantConfiguration` was applied in the same namespace. The operator
must also be able to read the source workload and its Pods.

Edit `migration-input.yaml`. Set the source workload, archive names and
`targetVerificationSecret`, and choose verification items that exist on the
source. `EntityRegistryIdentity` and `TodoItems` require entity-registry
entries; `IntegrationEntryIdentity` requires a config-entry ID. For example,
`zone.home` is a state, not an entity-registry entry. The CLI does not create
these items for you.

If there is no default StorageClass or there are several, set
`archiveStorage.storageClassName`. If you use an existing archive PVC instead,
it must have the right ownership, capacity and separation from source volumes.
Do not put secret values in `migration-input.yaml`.

<a id="1-scan-the-source"></a>
<a id="2-scan-the-source"></a>
## Scan the source

```sh
./bin/ha-operator-migrate scan \
  --source-url https://ha-source.example \
  --source-token-secret ha-source-token \
  --namespace home \
  --target ha-new > migration-report.json
```

The scan is read-only. Review `migration-report.json`, including each
classification and the report `id`. If the source changes, re-run `scan` and
review the new report before importing.

<a id="3-create-the-paused-migration-operation"></a>
## Create the paused migration operation

```sh
REPORT_ID="$(jq -er '.id | select(type == "string" and length > 0)' migration-report.json)"
./bin/ha-operator-migrate import \
  --report migration-report.json \
  --report-id "$REPORT_ID" \
  --namespace home \
  --target ha-new \
  --name ha-existing-migration \
  --source-token-secret ha-source-token \
  --recovery-key-secret ha-recovery-key \
  --execution-config migration-input.yaml \
  --confirm
```

This reads the `id` from the report you reviewed and creates a paused
operation; it does not start the backup. The command needs `jq`. Inspect the
operation:

```sh
kubectl -n home get homeassistantmigration ha-existing-migration -o yaml
```

<a id="4-inspect-read-only-preflight"></a>
## Inspect read-only preflight

```sh
./bin/ha-operator-migrate preflight \
  --namespace home \
  --name ha-existing-migration \
  --output json
```

Preflight is read-only. Review `controllerChecks` and `freshChecks` and fix
the reported problems before continuing. `archive-profile` may be `Unknown`
with `ArchivePending` before a backup exists. Availability of the backup
command can also be `Unknown`: the next step requires your explicit
acknowledgement of that uncertainty. Other required unknown checks block their
stage. A successful preflight does not guarantee a successful restore.

<a id="5-approve-and-observe-each-execution-stage"></a>
## Approve and observe each execution stage

Before each approval, check the current operation:

```sh
./bin/ha-operator-migrate status \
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

Follow `nextActions` and check status before **each** approval. If a stage is
blocked, fix the reported cause; do not edit approvals or delete evidence to
force progress.

When backup is ready for approval, confirm the settings and then the backup.
The second command acknowledges that the operator cannot confirm in advance
whether Home Assistant will accept the backup command:

```sh
./bin/ha-operator-migrate approve --namespace home --name ha-existing-migration \
  --stage backup-settings-stable --confirm
```

Check `status` again before approving the backup:

```sh
./bin/ha-operator-migrate approve --namespace home --name ha-existing-migration \
  --stage backup --confirm --acknowledge-unconfirmed-backup-command
```

Wait for `BackupReady` and check `status` again. Stop the source yourself only
when status asks for source-stop, and verify that all source Pods have terminated.
Then approve the stages when the current status permits them:

```sh
./bin/ha-operator-migrate approve --namespace home --name ha-existing-migration \
  --stage source-stop --confirm
```

Check `status` and wait for the operator to observe that the source has stopped.
When the restore stage is ready for approval, run:

```sh
./bin/ha-operator-migrate approve --namespace home --name ha-existing-migration \
  --stage restore --confirm
```

The acknowledgement permits at most one backup request; it does not confirm
that the command is available or approve other unknown checks. If its result
is `Unknown`, stop and follow [Unknown outcome and manual return](#unknown-outcome-and-manual-return).
Never delete a Job, receipt, archive or PVC to force progress.

<a id="6-verify-resume-and-manually-cut-over"></a>
## Verify, resume, and manually cut over

After the controller reports verification, read the published result:

```sh
./bin/ha-operator-migrate verify \
  --namespace home \
  --name ha-existing-migration \
  --output json
```

Wait until `verify` reports `"verified": true`. This is the operator's recorded
result, not a live check or an approval. Also inspect the target yourself.
When status asks for it, approve `resume`:

```sh
./bin/ha-operator-migrate approve --namespace home --name ha-existing-migration \
  --stage resume --confirm
```

Perform traffic cutover yourself only after the target has been validated.
Then record that human action separately:

```sh
./bin/ha-operator-migrate approve --namespace home --name ha-existing-migration \
  --stage manual-cutover --confirm
```

`resume` is not cutover. A ready Pod or successful HTTP response alone does
not mean migration is complete; `Completed` requires both approvals.

For an independent trial report, write the allowlisted diagnostics document.
It contains protocol phases, reason codes, check results and local pseudonyms;
it never contains Secret values, source addresses, archive content or raw HA
data. The pseudonym mapping exists only while the command runs:

```sh
./bin/ha-operator-migrate diagnostics --namespace home \
  --name ha-existing-migration --out diagnostics.json
```

<a id="7-review-imported-resources"></a>
## Review imported resources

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

The operator then compares the imported declaration with the source object.
This does not enable normal synchronisation or deletion.

Conflicts and unsupported objects need manual handling. Removing an imported
resource does not delete the corresponding object in Home Assistant.

## Scope and deferred integrations

Migration does not move every integration automatically. Review the scan
report and handle unsupported objects yourself. Keep the operator version that
accepted the migration until it is resolved: older versions might not be able
to resume it. Do not edit accepted requests to force a downgrade.

For supported versions and limitations, see
[compatibility](../reference/compatibility.md). For individual fields, see the
[`HomeAssistantMigration` API reference](../reference/api.md#homeassistantmigrationspec).

## Cancel safely

Request cancellation through the CLI:

```sh
./bin/ha-operator-migrate cancel \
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

If `status` reports `Unknown`, do not rerun backup, upload, or restore.
Preserve the operation and its receipts, then follow
[resolve an unknown migration outcome](resolve-unknown-migration-outcome.md).

<a id="path-b-observe-the-original-attempt"></a>
For an unknown backup outcome, start by
[checking the original attempt](resolve-unknown-migration-outcome.md#check-the-original-backup-attempt).

<a id="path-a-acknowledge-a-separate-new-attempt"></a>
A [separate backup attempt](resolve-unknown-migration-outcome.md#acknowledge-a-separate-backup-attempt)
requires its own decision and fresh checks. Neither cancel nor abort performs
automatic rollback; see
[return to the source safely](resolve-unknown-migration-outcome.md#return-to-the-source-safely).
