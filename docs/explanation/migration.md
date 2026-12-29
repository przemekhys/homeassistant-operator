# How migration works

*Explanation — why migration uses separate checks, approvals and a manual handover.*

Moving Home Assistant involves more than copying files. The source can change
while a backup is being made, a network response can be lost, and a restored
instance may need attention before it is safe to use. The operator therefore
uses an experimental, explicitly approved workflow instead of assuming that
each step succeeded.

For the steps to perform a migration, see
[Migrate an existing Home Assistant instance](../how-to/migrate-existing-instance.md).
The [compatibility reference](../reference/compatibility.md) describes the
qualified versions and the limits of the available test evidence.

## Source, target and storage

The **source** is the existing Home Assistant instance. The **target** is a
new operator-managed instance. The migration uses an archive volume for the
backup and a separate target data volume for the restore. It does not reuse the
source's data volume or adopt an existing target data volume.

This separation matters because the source remains the fallback if the
restore cannot be validated. A backup being present does not by itself prove
that a restore will succeed or that every integration will work afterwards.

## Checks and approvals have different jobs

The CLI first scans the source and produces a report. An import based on a
reviewed report creates a paused migration operation. Preflight then reports
what can be checked without starting a backup or restore. A check can be
`Pass`, `Fail` or `Unknown`: not being able to check something is not the same
as success.

Preflight cannot prove in advance that Home Assistant will accept a backup
creation command. The backup approval therefore asks the administrator to
acknowledge that uncertainty. This permits at most one dispatch; it does not
make other missing checks pass. Before a backup exists, the archive check can
also be unknown because there is no archive to inspect yet.

Approvals authorise individual stages, not the whole migration. The operator
checks the operation's identities and evidence as it progresses. Changing
inputs or losing required evidence can block a later stage even after an
earlier check passed. A preflight result is not a promise that a later restore
will work.

## Why an archive needs more than a checksum

A checksum identifies a file, but does not show which Home Assistant request
created it or whether it contains a usable backup. The worker binds the
accepted request to the backup ID and agent, records source evidence, then
validates the downloaded archive against that evidence. It checks the complete
authenticated payload and archive structure without extracting plaintext;
the digest and size cover the same local file. The outer metadata is not
described as cryptographically signed.

The descriptor, archive and evidence must continue to refer to the same
operation. A recreated descriptor cannot reuse a previous Job's success:
the validation Pod's termination message binds the descriptor UID and archive
digest. Recovery-key references pin the Secret UID and resourceVersion; the
evidence records neither the key nor its hash.

An immutable descriptor is not rewritten when validation fields are missing.
If the original accepted receipt and source evidence are complete, a read-only
worker can revalidate the archive and publish a separate descriptor bound to
the same request. Contradictory identities or digests are not repaired this way.
The [compatibility reference](../reference/compatibility.md#existing-evidence-and-downgrade-compatibility)
describes the limits for historical evidence and older operator versions.

## Why an unknown result is not retried automatically

If a response is lost, Home Assistant may have created a backup even though
the operator did not receive confirmation. Sending the request again could
create a second backup. The same uncertainty can apply to other external
operations, so the operator does not automatically repeat an ambiguous backup,
upload or restore.

For an unknown backup outcome, the operator can request a read-only
observation only when it can bind the candidate backup to the original
accepted receipt and the other required evidence. A backup name, timestamp or
matching settings alone do not prove which request created it. Observation is
not the same as a validated archive or permission to restore.

A separate new attempt is a different decision, not a retry of the original
operation. It needs its own migration, fresh checks and approval, plus an
explicit acknowledgement that two backups or concurrent work may result. It
cannot adopt the old migration's target data PVC. The original operation and
its evidence remain important for understanding what happened.

## Why the handover is manual

The operator can verify the configured items in the restored target, but that
does not establish that the whole home, every integration or external traffic
is working. `verify` reads the operator's recorded result; it is not a live
probe of the target. An administrator must inspect the target, decide when it
is safe to resume, and switch traffic. Resume and manual cutover are separate
approvals.

Cancellation stops new stages and local work, but cannot undo a request
already accepted by Home Assistant. Neither cancellation nor abort performs
automatic rollback or switches traffic back.

## Network trust

The source connection used by the CLI and migration components requires HTTPS
with a certificate they trust. This is separate from the experimental
trusted-homelab verification transport inside the cluster, which uses
unencrypted HTTP and does not provide mutual TLS or confidentiality. Cluster
nodes and network administrators can observe that traffic. This profile is not
suitable for a shared or untrusted cluster.

The optional isolation webhook is a separate profile. When reserved proxy
credentials are used, it relies on Kubernetes controllers authenticating with
their individual service accounts; a shared controller-manager identity does
not establish which controller created a credential-bound Pod. The
trusted-homelab profile does not claim cryptographic workload identity and does
not require that webhook or CNI probes.
