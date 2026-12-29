# Resolve an unknown migration outcome

*How-to — inspect an uncertain migration without automatically repeating an operation.*

If migration status reports `Unknown`, **do not rerun backup, upload, or
restore**. The original operation might have succeeded even though the
response was lost. Keep the migration, its receipts, Jobs and archive while
you investigate; do not delete evidence to force progress.

The observation and separate-attempt procedures below apply **only to an
unknown backup outcome**. They do not resolve an unknown upload or restore.
For those stages, inspect the operation and its evidence and consult an
administrator; do not assume that repeating the action is safe.

## Before you begin

- Use the same cluster, namespace and CLI release as the original migration.
  The examples use `home`, `ha-existing-migration` and
  `./bin/ha-operator-migrate`, as in the
  [migration guide](migrate-existing-instance.md).
- You need `kubectl` and `jq`, plus permission to read the migration and its
  receipt ConfigMap.
- Check the current status and its `nextActions`:

  ```sh
  ./bin/ha-operator-migrate status \
    --namespace home --name ha-existing-migration --output json
  ```

Try to check the original backup first. A separate attempt is a different
operation with additional risks, not an automatic retry.

## Check the original backup attempt

Find the request ID from the original operation:

```sh
REQUEST_ID="$(kubectl -n home get homeassistantmigration ha-existing-migration -o json |
  jq -er '[.spec.executionRequests[]? | select(.stage == "backup") | .requestID |
    select(type == "string" and length > 0)] |
    if length == 1 then .[0] else error("Expected one backup request") end')"
```

If the command fails or does not return exactly one request, stop and inspect
the operation. Do not select a different backup based on its name or time.
Otherwise, read the candidate backup ID from its `Accepted` receipt:

```sh
RECEIPT_SUFFIX="$(printf '%s' "${REQUEST_ID#sha256:}" | cut -c1-40)"
BACKUP_ID="$(kubectl -n home get configmap "migration-receipt-$RECEIPT_SUFFIX" -o json |
  jq -er '.data["receipt.json"] | fromjson | select(.phase == "Accepted") |
    .jobID | select(type == "string" and length > 0)')"
```

If the receipt or ID is missing, stop: the outcome remains `Unknown`. The
extracted ID is a candidate, not proof of provenance. The operator checks the
receipt, original source bindings and credentials before accepting it.

Ask the CLI to check whether a read-only observation can be requested:

```sh
./bin/ha-operator-migrate backup-outcome observe \
  --namespace home --name ha-existing-migration --backup-id "$BACKUP_ID"
```

If the result is `Unknown`, preserve the evidence and consult an administrator.
If it is `ConfirmationRequired`, request the observation:

```sh
./bin/ha-operator-migrate backup-outcome observe \
  --namespace home --name ha-existing-migration --backup-id "$BACKUP_ID" --confirm
```

`ObservationRequested` means only that the operator will inspect the original
attempt. It is not a verified backup or permission to restore. The operator
must still validate the archive and pass the normal restore checks. If the
response to this observation request is lost, the same observation command can
be repeated; it does not create another backup.

## Acknowledge a separate backup attempt

A separate attempt can create two backups, concurrent work, additional storage
use and retention effects. It is possible only if the target data PVC does not
already exist. If `<target>-data` belongs to the original migration, a new
operation cannot adopt it; stop and retain the original operation and evidence.

If the PVC does not exist and you accept the risks:

1. Create a separate migration for the same source and target, with a different
   operation name, archive PVC and descriptor. Keep the original operation.
2. Record your decision, replacing `ha-new-attempt` with the already-created
   operation's name:

   ```sh
   ./bin/ha-operator-migrate backup-outcome retry \
     --namespace home --name ha-existing-migration --new-name ha-new-attempt \
     --confirm --acknowledge-duplicate-risk
   ```

This records consent only: it does not start a backup or replace fresh preflight
and backup approvals. Do not remove the original operation or its evidence to
force the new attempt.

## Return to the source safely

Before starting the source again, stop the target and confirm that its data
remains available. Neither cancel nor abort performs automatic rollback, deletes
source data or changes traffic routing. Switch traffic manually only after you
have checked the instance you intend to use.

For why an unknown outcome is not automatically repeated, see
[how migration works](../explanation/migration.md#why-an-unknown-result-is-not-retried-automatically).
