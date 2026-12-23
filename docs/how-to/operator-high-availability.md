# Run the operator with high availability

The high-availability (HA) profile runs three operator replicas on separate
nodes. If the leader becomes unavailable, another replica can take over.
Ready replicas also serve admission requests.

This makes the **operator** highly available, not the Home Assistant instance:
each `HomeAssistant` resource still runs a single StatefulSet-managed instance.

## Prerequisites

- An operator release that supports the HA profile.
- Three schedulable worker nodes with distinct `kubernetes.io/hostname` labels.
  Without enough eligible nodes, replicas remain `Pending`.
- Network connectivity from the API server to the webhook. The chart's
  `metricsNetworkPolicy.enabled` blocked admission in the tested k3s topology;
  leave it disabled unless you have verified your cluster's CNI and topology.

## Enable HA with Helm

Add these settings to your operator values file:

```yaml
replicaCount: 3
highAvailability:
  enabled: true
```

Install or upgrade using the normal [installation](install-operator.md) or
[upgrade](upgrade-operator.md) procedure, passing your values file with
`--values`. When upgrading, retain your existing settings, including
`watchNamespaces`: leaving it empty changes the operator to deprecated
cluster-wide access. See
[which namespaces the operator watches](install-operator.md#which-namespaces-the-operator-watches).

The chart uses self-managed webhook certificates by default. To use
cert-manager, install its controllers and CRDs first and set
`webhook.certManager.enabled: true`.

## Enable HA with Kustomize

From a checkout with the desired operator version, use the `config/ha`
overlay:

```sh
kubectl apply -k config/ha
```

The overlay includes a NetworkPolicy; verify that your cluster permits
API-server traffic to the webhook. The Kustomize HA overlay with cert-manager
has not been verified.

## Verify the replicas

For the default operator namespace, run:

```sh
kubectl -n homeassistant-operator-system get pods \
  -l control-plane=controller-manager -o wide
```

Expect three pods with `READY` showing all containers ready, each on a
different node. Use your operator namespace if it differs from the default.

## Maintenance and limitations

The HA profile includes a PodDisruptionBudget that permits one voluntary
disruption when all three replicas are healthy. Use `kubectl drain` or the
Eviction API for planned node maintenance; direct pod deletion bypasses this
protection.

Use one webhook-enabled operator release per cluster unless admission is
explicitly scoped to the responsible release. Multiple releases in the same
namespace also contend for the same leader-election Lease.

With the default `webhook.failurePolicy: Ignore`, a write can succeed without
validation when the webhook is unavailable. Set it to `Fail` if writes must be
rejected while the webhook is unreachable. The migration-isolation and
migration-execution webhooks remain fail-closed independently of this setting.
