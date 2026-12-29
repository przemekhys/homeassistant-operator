# Compatibility

*Reference — the versions this operator is built and tested against. Look things up here; it does not teach.*

## Kubernetes

| | |
|---|---|
| Minimum | **1.30** — declared as the chart's `kubeVersion` constraint, so Helm refuses to install on anything older |
| Tested in CI | k3s **v1.36.4** (end-to-end suite, on k3d) |
| Distributions | Any conformant distribution. The project targets k3s on Raspberry Pi first, but nothing in it is k3s-specific. |

On Kubernetes 1.30–1.32, the migration CRD requires the default-enabled
`CRDValidationRatcheting` feature gate for `optionalOldSelf` validation. It is
stable in Kubernetes 1.33. Clusters with that feature gate disabled cannot
install the migration CRD.

The optional migration isolation webhook requires Kubernetes Job and
StatefulSet controllers to use individual service accounts
(`--use-service-account-credentials` on kube-controller-manager) for workloads
using reserved proxy credentials. The trusted-homelab profile does not require
this webhook, NetworkPolicy or CNI probes.

## Home Assistant

The operator does not pin a Home Assistant version: `spec.version` is passed
straight through to the image tag, and `stable` is the default.

| Behaviour | Applies to |
|-----------|------------|
| `http:` managed through Home Assistant's API | **2026.8 and newer** |
| `http:` managed in `configuration.yaml` | Older than 2026.8 |

The operator probes the instance for API support; see
[manage configuration](../how-to/manage-configuration.md#http-configuration-on-home-assistant-20268).

### Native backups

The native backup support policy covers Home Assistant Container **2026.11.0
and newer** with operator **1.8.0 or newer**. We do not support earlier Home
Assistant versions under this policy. They may work, but the minimum version
at which native backups work has not been established. This is a support
boundary, not a claim that the operator blocks older versions or that backups
cannot work with them.

The operator could already configure a backup schedule before version 1.8.0.
Version 1.8.0 added the documented native backup capabilities including
one-shot requests, status observations and encryption-key retention. A support
policy covering newer Home Assistant versions is not a guarantee that every
future release has been tested.

Native backup and recovery were tested on Home Assistant Container
**2026.10.4**; this individual result does not establish an exhaustive
compatibility matrix. See the
[native backup validation record](../development/testing-validation-records.md#native-backup-validation-record).

These results do not qualify external databases, external backup agents or
services, credential validity after restore, or MFA recovery. A successful
backup observation does not prove recovery. In-place restore on an
operator-managed instance has not been validated end to end; see
[Home Assistant's restore instructions](https://www.home-assistant.io/common-tasks/general/backups/#to-restore-a-backup-on-your-current-system).

<a id="experimental-migration-restore"></a>
<a id="migration-backup-archive-validation"></a>
### Migration compatibility

Migration uses both format and capability checks **and** a target-version
allowlist. Passing one check does not imply that the others will pass.

| What is checked | Current requirement |
|---|---|
| Source | The operator can read the source version and protected backup settings. The source version must have the comparable stable form `YYYY.M.P`. The observed settings and recovery key must match the approved backup scope. |
| Target version | The declared target version must be in the operator's qualified version table: **2026.11.0** or **2026.12.2**. It must not be older than the source. |
| Running target | Before restore, the operator checks that the running version matches the declaration and observes a restore route advertising POST. This read-only observation is not proof that restore will succeed. |
| Archive | New archives are checked against the actual format and source evidence, not accepted solely because their version is listed. The detected profile is `ha-metadata-v2-securetar-v3-gzip-tar-v1`: outer TAR metadata version 2 and an authenticated SecureTar v3 gzip/TAR payload. |

Custom tags and prereleases are not comparable stable versions and cannot pass
the version checks. `ha-operator-migrate version --output json` reports the
qualified versions for that CLI; use the CLI from the same release as the
operator.

Older descriptors using the version-specific profiles for **2026.11.0** and
**2026.12.2** remain recognised when their bindings and validation evidence
are complete. A recognised format or a listed target version alone does not
prove that a backup can be restored or that integrations will work afterwards.

The available migration evidence covers Home Assistant Container and
`backup.local` in disposable environments. Migration from Home Assistant OS,
including Apps and their data, is not qualified. Additional folders, external
databases and external backup agents are also outside the qualified scope;
the evidence does not cover every Home Assistant version. The
[migration validation record](../development/testing-validation-records.md#migration-validation-record)
distinguishes tests on the migration branch from tests after integration; it
does not establish a released artifact.

Preflight reports `Pass`, `Fail` or `Unknown`. A required unknown check can
block its stage; before backup, `archive-profile` can be `Unknown` with
`ArchivePending`. An unconfirmed backup command requires explicit
acknowledgement for one attempt and does not waive other required checks.
See [how migration checks and approvals work](../explanation/migration.md#checks-and-approvals-have-different-jobs).

#### Existing evidence and downgrade compatibility

| Case | Compatibility |
|---|---|
| Historical descriptor with a supported version-specific profile | Recognised only with matching bindings, profile, validator and complete evidence. |
| Descriptor missing validation fields | A read-only worker can publish a separate validated descriptor only when the original accepted receipt and source evidence are complete. Contradictory identities or digests are not repaired. |
| Historical receipt without a source version | Blocked pending independent revalidation; automated revalidation of this missing observation is not implemented. |
| Accepted request with backup-command acknowledgement | A controller predating acknowledgement cannot resume it. |
| Detected-format or 2026.12.2 descriptor on an older controller | The older controller may reject it, including after a downgrade. Compatibility with new source-version receipt bindings and revalidated descriptors is not established. |
| Accepted request with explicit archive StorageClass | An operator predating StorageClass selection cannot resume it. |

Preserve the operation and its evidence and return to a compatible operator
version. Do not edit accepted history or retry a backup to force a downgrade.

#### Archive limits

The worker validates the archive against the source evidence, including its
metadata, authenticated payload, gzip CRC and TAR structure. A hash or
source-side recovery-key check alone is not sufficient. The outer metadata is
not described as cryptographically signed. See
[how migration works](../explanation/migration.md#why-an-archive-needs-more-than-a-checksum).

| Bound | Limit |
|-------|-------|
| Backup metadata | 1 MiB |
| SecureTar plaintext block | 1 MiB, plus the format's authentication overhead |
| Decompressed TAR stream | 64 GiB |
| TAR entries | 1,000,000 |
| Path length / cumulative path bytes | 4 KiB / 64 MiB |
| Worker Job deadline | 55 minutes |
| Automatic read-only continuations | 3, separated by at least one minute |

Absolute/traversing paths, duplicate entries, links, unsupported entry types,
GNU TAR extensions and unrecognised metadata are rejected. Standard PAX
path/size/time fields are accepted. Worker Jobs use `Never`, zero backoff and
no history TTL.

`BackupReady` describes a verified restore input, not a successful restore or
working integrations. Backup settings and key stability remain an explicit
operational requirement, not an atomic HA lock.

#### Trusted-homelab migration scope

Migration execution is an experimental, default-off profile for one trusted
Kubernetes cluster. Target verification uses internal HTTP without mTLS or
confidentiality; it is not suitable for shared or untrusted clusters.
Automatic rollback and automatic traffic cutover are not supported.
Backup-outcome observation and the full acceptance matrix remain experimental.
The release pipeline packages migration CLI binaries and their guide with
signed checksums; see [verify signed releases](../how-to/verify-signed-releases.md).
For the tested scope, see the
[migration validation record](../development/testing-validation-records.md#migration-validation-record).

### Migration CLI and operator version

The migration CLI (`ha-operator-migrate`) is supported only with the operator
release of the same tag and commit; mixing versions is unsupported. The packaged
CLI reports its version, commit and HA profile through
`ha-operator-migrate version`. Use the matching operator release; local
development artifacts are not a versioned release.

### Migration adoption

| Resource | Current scope |
|---|---|
| Floor | The scanner can mark complete, unambiguous floors as importable. Import creates paused declarations. |
| Integration | The scanner marks entries with an ID as unsupported; entries without an ID are incomplete. Adoption remains blocked because complete configuration cannot be verified. |
| Area, Label, Scene, Script and storage Dashboard | Read-only adoption of manually prepared resources is covered by controller tests; the scanner does not import these kinds. |
| Automation | Adoption remains blocked when its complete managed configuration cannot be verified; the scanner does not import it. |

Adoption does not enable normal updates or deletion in Home Assistant. For
ownership boundaries, see
[who owns the generated resources](../explanation/resource-ownership.md#migration-resources).
The [adoption validation record](../development/testing-validation-records.md#migration-adoption-validation-record)
distinguishes controller and end-to-end coverage.

## Container image architectures

The operator image is published for `linux/arm64`, `linux/amd64`, `linux/s390x`
and `linux/ppc64le`. The migration CLI is packaged separately for Linux
`amd64` and `arm64`.

## Optional cluster components

These components affect particular features or workloads. They are not all
required to install the operator; their absence has the effects listed below.

| Component | Needed for | Without it |
|-----------|-----------|------------|
| [cert-manager](https://cert-manager.io/) | TLS certificates for Ingress and Gateway exposure | `CertManagerAvailable=False`; exposure keeps working over HTTP, and certificates appear once you install it |
| [Gateway API](https://gateway-api.sigs.k8s.io/) CRDs | `spec.gateway` exposure | Use `spec.ingress` instead |
| Pod Security Admission | Enforcing the `restricted` profile on the operator's namespace | The namespace labels are inert; the operator pod is compliant regardless |
| A default StorageClass | Home Assistant's persistent volume | The instance's volume stays `Pending` |

## Building from source

| | |
|---|---|
| Go | **1.27** or newer (`go.mod`) |
| Container runtime | Docker or Podman |

See [contributing](../development/contributing.md).
