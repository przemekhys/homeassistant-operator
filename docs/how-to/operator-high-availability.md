# Run the operator with high availability

*How-to — enable the supported three-replica operator profile, verify takeover and maintain it safely.*

The HA profile keeps the operator reconciling and serving admission after one
worker node becomes unavailable. It does **not** make a Home Assistant
instance highly available: a `HomeAssistant` workload is still a single
StatefulSet-managed instance unless you design its storage and deployment
separately.

## Prerequisites

- Helm 3 or 4 and `kubectl` configured for the target cluster.
- At least **three schedulable worker nodes**. Each operator replica is
  required to run on a different `kubernetes.io/hostname`; with fewer nodes a
  replica remains `Pending` instead of pretending the profile is healthy.
- `watchNamespaces` and any other release settings appropriate for your
  cluster. Install the chart through **Helm** with the default self-managed
  webhook certificate, or opt in to cert-manager on a cluster where
  cert-manager (including its CRDs) is already installed.
- Do not enable `metricsNetworkPolicy.enabled` together with the HA profile on
  a cluster whose network policy implementation filters API-server calls to
  webhook pods. That combination blocked admission in the tested k3s topology;
  leave it disabled unless you have verified your CNI/topology end to end.

The profile is opt-in and requires exactly three replicas. It renders:

- a Deployment with required per-release pod anti-affinity on
  `kubernetes.io/hostname`;
- a `policy/v1` PodDisruptionBudget with `minAvailable: 2` selecting only
  that release's operator pods;
- bounded rolling updates (`maxSurge: 0`, `maxUnavailable: 1`) so a rollout
  does not require a fourth node merely to surge a pod;
- existing self-managed certificate bootstrap/rotation and webhook readiness;
  every ready replica, not only the leader, can serve admission.

The HA profile sets the readiness probe to `/readyz/webhook`, which is provided
only by an operator image with handler and local-TLS readiness. Older images
answer `/readyz` with process health and return 404 for `/readyz/webhook`, so the
HA Deployment intentionally keeps those pods NotReady. Upgrade the operator image
to a matching readiness-capable release before enabling HA; do not treat a
successful `helm --wait` during a mixed-image rollout as proof that an older
image serves admission.

The chart's HA preflight evaluates `matchLabels` and the `In`, `NotIn`, `Exists`
and `DoesNotExist` label-selector operators when checking a required hostname
`podAffinity` term. Empty selectors match all pods; missing/null selectors match
none. For namespace scope it evaluates explicit `namespaces` and
`kubernetes.io/metadata.name` constraints; a `namespaceSelector` using other
namespace labels or unsupported operators is intentionally not treated as a
definite match (the scheduler still enforces it at runtime). Prefer explicit
`namespaces` or `kubernetes.io/metadata.name` when you need deterministic
render-time validation.

## Enable the profile

Use explicit values; do not place `highAvailability.enabled: true` in a
shared values file that still sets a different `replicaCount`:

```yaml
image:
  repository: ghcr.io/przemekhys/homeassistant-operator
  tag: "1.1.0"
replicaCount: 3
# Copy your existing watchNamespaces list here; never leave it empty on an upgrade.
watchNamespaces:
  - homeassistant
highAvailability:
  enabled: true
webhook:
  enabled: true
  failurePolicy: Fail          # make admission failures visible instead of silently skipping validation
  certManager:
    enabled: false             # self-managed by default; set true only with cert-manager installed
```

Install or upgrade with the normal Helm procedure, including the explicit CRD
update step documented in [upgrade the operator](upgrade-operator.md):

```sh
VERSION=1.1.0
helm upgrade --install homeassistant-operator \
  oci://ghcr.io/przemekhys/charts/homeassistant-operator \
  --version "$VERSION" \
  --namespace homeassistant-operator-system --create-namespace \
  --values ha-values.yaml --wait --timeout 5m
```

Carry the existing `watchNamespaces` list into `ha-values.yaml` before running
this command. Omitting it or passing an empty list selects the deprecated
cluster-wide `ClusterRoleBinding`, expanding a namespace-scoped operator into a
cluster-wide Secret reader and writer during the rollout without failing
readiness. Before applying, render the release and confirm namespace-scoped
bindings:

```sh
helm template homeassistant-operator \
  oci://ghcr.io/przemekhys/charts/homeassistant-operator \
  --version "$VERSION" \
  --namespace homeassistant-operator-system \
  --values ha-values.yaml > /tmp/ha-rendered.yaml
grep -E '^kind: (RoleBinding|ClusterRoleBinding)' /tmp/ha-rendered.yaml
```

Expect one `RoleBinding` per watched namespace and no
`homeassistant-operator-manager-rolebinding` `ClusterRoleBinding`. If you are
working from a local source checkout, replace the OCI reference in both
commands with the checkout's `charts/homeassistant-operator` directory.

If you use `webhook.failurePolicy: Ignore`, a successful write does not prove
that admission validated it: while no webhook replica is reachable Kubernetes
may accept the object without validation. Strict rejection requires `Fail` and
at least one ready webhook endpoint. Migration-isolation and migration-execution
webhooks are always fail-closed independently of the general policy.

### Kustomize overlay

For Kustomize installations, the equivalent opt-in profile is the `config/ha`
overlay. It builds on `config/default` and adds three replicas, bounded rollout,
required per-release hostname anti-affinity and the same `minAvailable: 2` PDB:

```sh
kubectl kustomize config/ha > /tmp/ha-kustomize.yaml
kubectl apply -k config/ha
```

The overlay keeps the default `config/default` single-replica behavior unchanged;
use `config/ha` only when three schedulable nodes are available. Verify its
rendered constraints with the repository's `make verify-ha-manifests` gate.

## Verify placement, leadership and admission

```sh
NS=homeassistant-operator-system
RELEASE=homeassistant-operator

kubectl -n "$NS" get pods -l app.kubernetes.io/instance="$RELEASE" -o wide
kubectl -n "$NS" get pdb -l app.kubernetes.io/instance="$RELEASE" -o wide
kubectl -n "$NS" get lease -o wide
kubectl -n "$NS" get endpointslices -o wide
```

Expect three Ready pods on three distinct nodes and PDB `minAvailable: 2`.
The leader-election Lease is named `a26346d9.homeassistant.io`; its holder is
the one replica currently running leader-only controllers. Confirm readiness
of each webhook endpoint, not just the Deployment, and keep at least one
replica ready during maintenance. With `webhook.enabled=true`, an individual
pod is not ready until its local TLS handshake and handler registration work;
a follower can be ready and serve admission without holding the Lease.

For a manual smoke check, dry-run a valid and an invalid resource against the
API server (dry-run performs admission without persisting the object) and
verify that an invalid object is rejected by the webhook, not merely by the
CRD schema. Treat an accepted invalid object under `Ignore` as missing
validation, not as success.

## Maintenance, failures and upgrades

- **Node failure**: if the leader's node becomes unavailable, the remaining
  replicas elect a new leader automatically. Controller-runtime uses a
  time-bounded Lease; recovery is not instantaneous and a zero-downtime
  guarantee is not made. The webhook has two remaining ready endpoints once
  endpoints converge.
- **Pod restart**: delete one follower pod and verify it returns Ready while
  admission continues on the others. Do not confuse a pod deletion with node
  loss: PDB does not protect against unplanned node failures, and direct pod
  deletion bypasses eviction protection.
- **Planned maintenance**: use `kubectl drain` or the Eviction API so the PDB
  is respected. With three healthy replicas, one voluntary disruption is
  allowed; another is refused until a replacement is Ready. `kubectl cordon`
  alone does not evict running pods, but a node left cordoned can leave a
  replacement `Pending` until uncordoned.
- **Upgrade**: update CRDs explicitly, then run `helm upgrade`. Keep the
  `replicaCount: 3` and `highAvailability.enabled: true` values during the
  upgrade. The rollout removes one old pod at a time (`maxUnavailable: 1`,
  `maxSurge: 0`) and preserves existing Home Assistant custom resources.
  Customizing `webhook.port` away from the default `9443` requires an operator
  image that supports `--webhook-port`; the chart omits that flag for the
  default port, but an older image override cannot parse the flag. Upgrade the
  image together with the chart, and roll both back together if an upgrade
  fails. If `metricsNetworkPolicy.enabled=true` governs API-server traffic,
  stage the existing `allow-webhook-traffic` NetworkPolicy with both the old
  and new webhook ports while retaining its existing `webhook: enabled`
  namespace-selector restriction; do not remove or disable the policy, because
  that would also remove the metrics and webhook isolation (and could expose
  unauthenticated metrics when `metrics.secure=false`). Remove the old port only
  after no Ready old endpoint remains.
- **Multiple releases**: two independent operator releases in the same
  namespace contend for the same Lease and are not supported as independent
  installations. Separate namespaces isolate the Leases but do **not** provide
  independent migration-webhook isolation: cluster-scoped migration-isolation
  and migration-execution webhooks match the same reserved
  `migration-proxy-*` Secret/ConfigMap requests across namespaces, and each
  release's handler recognizes only its own release's operator ServiceAccount.
  A write allowed by release A's handler can therefore be denied by release B's
  healthy handler. Namespace separation alone is not sufficient for independent
  webhook-enabled installations; run one webhook-enabled operator release per
  cluster unless admission is explicitly scoped to the responsible release.

## Certificates and trusted admission

Self-managed webhook certificates are generated by the operator, stored in the
release's `-webhook-server-cert` Secret, projected into every pod, and their CA
is injected into the release's `ValidatingWebhookConfiguration`. Each replica
loads the projected key pair per TLS connection, so delayed projection and
rotation are recovered without adding a sidecar; concurrent replicas use
optimistic updates and settle on the shared Secret. Temporary errors during
rotation are possible; verify all ready endpoints and admission after
stabilization.

With `webhook.certManager.enabled=true`, cert-manager issues the serving
certificate and injects the CA. Requires cert-manager's CRDs and controllers;
the operator does not install or silently substitute another provider. If
cert-manager is missing, the requested provider is unavailable rather than
falling back to self-managed certificates. The Helm path with both
self-managed and cert-manager providers was exercised on a three-node k3s
cluster; the manually enabled cert-manager variant of the Kustomize overlay
has not been verified and is not claimed as supported HA scope.

## Scope and known limits

Verified behavior in the isolated k3s test environment (Kubernetes 1.37,
k3s 1.37, Helm 4.3, operator image built from this branch):

- three replicas on distinct agent nodes, bounded rollout and PDB behavior;
- node loss and leader takeover, follower restart, first start, webhook
  admission before/after takeover, self-managed rotation with leader loss,
  cert-manager issuance/reissue and both `Fail`/`Ignore` semantics;
- observed test-run results: leader failover 71.7–88.9 seconds, self-managed
  certificate cold start including rotation and leader loss 211.0 seconds,
  cert-manager cold start 93.1 seconds, scheduling/PDB disruption 37.3 seconds
  and Helm upgrade 25.5 seconds; in the failover smoke test the new Lease was
  visible at the first readiness-loss observation and Service reconciliation
  took 2.0–2.5 seconds after observing the new leader. These are observations
  from an isolated test environment, not an SLA or a zero-downtime guarantee;
- single-replica installations remain the default and continue to render
  without PDB or required anti-affinity. Non-HA `replicaCount` values are
  preserved outside the profile.

Not claimed: high availability of Home Assistant itself, survival of multiple
simultaneous node failures, control-plane or network partitions, fencing
against split-brain beyond Kubernetes Lease semantics, multiple independent
webhook-enabled operator releases in one cluster, Kustomize cert-manager HA,
and combining the chart's NetworkPolicy template with HA on k3s (the policy
blocked API-server-to-webhook traffic in testing). Always verify the actual
cluster topology and admission behavior before relying on the profile.

For metrics, every replica publishes its own cache-derived snapshot
independently of leader election. Aggregate with `max by` for problems and
`min by` for the healthy view; missing series or an unsynchronized observer is
missing data, not health. `leader_election_master_status` identifies the
reconciling replica.
