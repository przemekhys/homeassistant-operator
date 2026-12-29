# Who owns the generated resources

*Explanation — why the operator overwrites hand-edited ConfigMaps, and what that means for a GitOps workflow. Nothing here needs a cluster.*

Every ConfigMap, Secret and workload the operator creates is derived state: on
each pass it is recomputed from its declared inputs — the custom resource, plus
any Kubernetes Secrets that resource points at. The derived object itself is
never an input. Editing it directly is therefore not "a change the operator will
merge"; it is a difference the next reconcile will erase, usually within seconds.

This is what makes the whole setup safe to drive from Git. Because derived state
is never authoritative, a manual edit made in a hurry during an incident is
undone automatically rather than silently becoming the new truth nobody
remembers making.

Note what that does and does not buy you: the operator keeps derived objects
matching their inputs, but keeping those *inputs* matching your repository is a
separate job, done by a GitOps controller reconciling the custom resources and
Secrets themselves — see [Flux CD](../ecosystem/flux.md).

## Configuration ConfigMap

The generated ConfigMap is owned exclusively by the operator. Any direct edits to the ConfigMap are detected and reverted on the next reconcile. **Always edit the `HomeAssistantConfiguration` CR**, not the ConfigMap.

Editing `home-configuration` directly is not "a change the operator will pick
up" — the next pass regenerates that ConfigMap from the
`HomeAssistantConfiguration` and your edit is gone. Change the resource instead:
[manage configuration](../how-to/manage-configuration.md).

## How secrets are composed

1. The operator reads all referenced Kubernetes Secrets
2. It merges their keys into a single YAML document
3. The result is stored in a Kubernetes `Secret` named `<ha-name>-generated-secrets`
4. A SHA-256 hash of the content is written to the StatefulSet pod template annotation
5. Kubernetes detects the annotation change and performs a rolling restart (configurable)

## The generated secrets Secret

The composed `secrets.yaml` lands in a Kubernetes `Secret` named
`<ha-name>-generated-secrets`. It is derived state like any other: edit the
source Secrets or the `HomeAssistantSecrets` resource, never the generated one.
See [manage secrets](../how-to/manage-secrets.md).

## Migration resources

A `HomeAssistantMigration` owns only the resources created for its operation:
its archive descriptor and PVC, worker Jobs and receipts, and minimal
migration-specific credential projections. The migration controller never adopts an existing target data PVC; it also never adopts a source workload, arbitrary Job, or user-managed Secret. This prevents a migration cleanup from deleting data it did not create.

Cancellation stops owned local worker Jobs first. It does not delete the archive or target PVC, undo an accepted Home Assistant request, restart the source, or alter traffic routing. Deleting the migration after local cleanup allows Kubernetes garbage collection of its owned resources; preserve the operation and archive while investigating `Unknown`.

The migration also owns the target `<target>-data` PVC it creates for restore.
Deleting the migration can make this PVC eligible for garbage collection, and
restored data may be lost depending on the storage reclaim policy. Retain the
migration until you have secured any target data you need.

After restore, recovered target data is not a configuration input for the
ordinary controller. A `migrationRestore` target does not create or apply a synthetic configuration that would overwrite recovered files. Resume and manual cutover are deliberate, separate user approvals; neither transfers ownership of the source workload or routing resources to the operator.

### Imported Home Assistant objects

Finding a matching object does not give the operator permission to change or
delete it. Imported declarations start paused. After the pause is removed,
supported resources can be compared with the existing object in Home
Assistant, but that read-only adoption does not enable normal updates or
deletion. Removing the Kubernetes declaration leaves the Home Assistant
object in place.

Some configurations cannot be fully read back from Home Assistant. For
example, a config entry's ID does not reveal all the values needed to verify
an integration's configuration, so its adoption remains blocked. The
[compatibility reference](../reference/compatibility.md#migration-adoption)
lists the current resource scope.

## What this costs you

The honest trade-off: you cannot make a quick fix in the cluster and have it
stick. During an incident that feels like an obstacle. It is the same property
that guarantees the cluster still matches your repository afterwards, when
nobody remembers what was changed at 3am — and that is worth more than the
convenience it takes away.
