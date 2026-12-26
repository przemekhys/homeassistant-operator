# Deploy a Home Assistant instance

*How-to — create and change a Home Assistant instance. Assumes the operator is installed.*

## Prerequisites

A `HomeAssistantConfiguration` CR with a matching `spec.homeAssistantRef.name` must exist before or alongside the `HomeAssistant` CR. Without it, the operator sets the named `WaitingForConfiguration` condition with an instruction to create the configuration, and uses a low-frequency fallback requeue instead of a tight loop.

## Minimal example

```yaml
apiVersion: ha.homeassistant.io/v1
kind: HomeAssistantConfiguration
metadata:
  name: home
spec:
  homeAssistantRef:
    name: home
  configuration: |
    default_config:
---
apiVersion: ha.homeassistant.io/v1
kind: HomeAssistant
metadata:
  name: home
spec:
  version: "2025.6"
  storage:
    size: 5Gi
  service:
    type: ClusterIP
```

## Add labels and annotations

`spec.labels` and `spec.annotations` are copied to both the generated StatefulSet
and its Pod template. Use your own qualified key domain for metadata consumed by
your cluster tooling:

```yaml
spec:
  labels:
    example.com/location: living-room
  annotations:
    example.com/owner: home-automation
```

Changing either map updates the StatefulSet and its Pod template. Because Pod
template metadata is part of the StatefulSet rollout template, such a change
rolls the Home Assistant pod. Metadata added directly by another controller is
preserved unless it uses a key managed through the `HomeAssistant` resource.

User labels are deliberately **not** added to
`StatefulSet.spec.selector.matchLabels`. The immutable selector contains only
the operator's stable identity labels, so adding or removing `spec.labels` does
not require replacing the StatefulSet.

The API rejects metadata keys managed by the operator:

- All annotation keys under `ha.homeassistant.io/*` are reserved.
- The labels `app.kubernetes.io/name`, `app.kubernetes.io/instance`, and
  `app.kubernetes.io/managed-by` are fixed selector labels and cannot be set in
  `spec.labels`.

Metadata syntax is validated during admission. Keys in both maps must be valid
Kubernetes qualified names (an optional DNS prefix, `/`, and a name). Label
values must follow Kubernetes label-value syntax: at most 63 characters, using
letters, digits, `-`, `_`, or `.`, and starting and ending with an alphanumeric
character when non-empty. Annotation values may contain arbitrary text.

## Keep the data when the resource is deleted

By default the operator sets a controller owner reference on the instance's PVC,
so deleting the `HomeAssistant` resource takes the PVC — and with it your Home
Assistant configuration, database and history — along with it. That is convenient
for throwaway instances and a disaster for a real one, especially when the
deletion is a GitOps reconcile you did not personally type.

To keep the volume:

```yaml
spec:
  storage:
    retainPVC: true
```

With this set, the operator removes its owner reference from the PVC, so nothing
garbage-collects it. Flipping the flag on an existing instance works in both
directions — the operator adds or removes the reference on the next reconcile,
without recreating the volume.

## Deleting an instance

```sh
kubectl delete ha home
```

What happens to the data depends on two independent settings, and both have to
point the same way for the data to actually survive:

| | `retainPVC: false` (default) | `retainPVC: true` |
|---|---|---|
| **PVC object** | Deleted with the resource | Stays |
| **Data** | Follows the StorageClass reclaim policy | Stays, until you delete the PVC yourself |

Once a PVC is deleted, whether the underlying volume and its contents are
destroyed is decided by the StorageClass, not by this operator:

```sh
kubectl get storageclass -o custom-columns=NAME:.metadata.name,RECLAIM:.reclaimPolicy
```

- `reclaimPolicy: Delete` — the usual default, including k3s's `local-path`. The
  volume and everything on it is removed as soon as the PVC goes.
- `reclaimPolicy: Retain` — the volume survives as a `Released` PersistentVolume.
  Your data is still there, but the volume will not be reused automatically; you
  reclaim it by hand.

So `retainPVC: true` on a `Delete` StorageClass still protects you, because the
PVC never goes away. And `retainPVC: false` on a `Retain` StorageClass leaves you
with an orphaned PV holding your data — recoverable, but not something you want
to discover during an incident.

For a deliberate clean teardown of a retained volume:

```sh
kubectl delete ha home
kubectl delete pvc home-data   # name: <ha-name>-data
```

## Verify

```sh
kubectl get ha home
```
```
NAME   READY   VERSION   AGE
home   True    stable    5m
```

The `VERSION` column echoes `spec.version`, so it shows `stable` if that is what
you asked for rather than the calendar version behind it.

```sh
kubectl describe ha home
```
```
Status:
  Phase:  Running
  Ready:  true
  Conditions:
    Type:    Ready
    Status:  True
    Reason:  StatefulSetReady
    Type:    BootstrapReady
    Status:  True
    Reason:  BootstrapCompleted
```

Every condition and reason is listed in the
[status conditions reference](../reference/conditions.md).

## Pin the Home Assistant version

Home Assistant image tag. Accepts any tag published to `ghcr.io/home-assistant/home-assistant`.

```yaml
spec:
  version: "2025.6"     # specific version (recommended)
  # version: "stable"   # latest stable
```

## Set the timezone

Timezone passed to the container. Defaults to `UTC`.

```yaml
spec:
  timezone: "Europe/Warsaw"
```

## Choose storage

Configures the PersistentVolumeClaim for `/config`.

```yaml
spec:
  storage:
    size: 10Gi
    storageClassName: local-path   # optional; uses cluster default if omitted
    accessMode: ReadWriteOnce      # optional; default ReadWriteOnce
```

## Mount additional volumes

Use `spec.additionalVolumes` to add native Kubernetes volumes to the Home
Assistant pod. Each `volumeMounts[].name` must match one `volumes[].name`. The
mount is added to the main Home Assistant container, not to the operator's init
containers or sidecars. Changing either list updates the pod template and rolls
out the Home Assistant pod.

## Run custom init containers

The `spec.initContainers` list runs in order after the
operator-managed init containers and before Home Assistant starts. A failed
init container prevents the pod from starting. Changes roll out the pod.
During migration restore preparation these containers do not run.

```yaml
spec:
  initContainers:
    - name: prepare-custom-files
      image: busybox:1.36
      command: ["sh", "-c", "mkdir -p /config/custom"]
      volumeMounts:
        - name: config
          mountPath: /config
```

Containers can mount `config` and volumes declared in `spec.additionalVolumes`;
mounts are not added automatically. Supported fields are `name`, `image`,
`imagePullPolicy`, `command`, `args`, `env`, `volumeMounts`, and `resources`.
The default image pull policy is `IfNotPresent`. Names must be unique and cannot
match operator-managed container names. Init containers have access to any
volumes and secrets explicitly granted to them; use trusted images and limit
their permissions.

## Additional volume example

This example requests a certificate through the
[cert-manager CSI driver](https://cert-manager.io/docs/usage/csi-driver/) and
mounts it at `/config/tls`:

```yaml
apiVersion: ha.homeassistant.io/v1
kind: HomeAssistant
metadata:
  name: home
  namespace: home-assistant
spec:
  additionalVolumes:
    volumes:
      - name: home-tls
        csi:
          driver: csi.cert-manager.io
          readOnly: true
          volumeAttributes:
            csi.cert-manager.io/issuer-name: ca-issuer
            csi.cert-manager.io/issuer-kind: Issuer
            csi.cert-manager.io/dns-names: >-
              ${POD_NAME}.${POD_NAMESPACE}.svc.cluster.local
    volumeMounts:
      - name: home-tls
        mountPath: /config/tls
        readOnly: true
```

Install the CSI driver before applying this resource. A namespaced `Issuer`,
PVC, Secret, or ConfigMap referenced by a volume must exist in the
`HomeAssistant` namespace. Cluster-scoped dependencies such as a
`ClusterIssuer` or `CSIDriver` must exist in the cluster. For a
`ClusterIssuer`, set `csi.cert-manager.io/issuer-kind: ClusterIssuer`.

The operator reserves these pod volume names:

- `config`
- `ha-configuration`
- `ha-recorder-db`
- `ha-secrets`
- `community-repositories`
- every name matching `device-N`, where `N` is a non-negative integer

It also reserves these mount paths in the Home Assistant container:

- `/config`
- `/config/configuration.yaml`
- `/config/configuration.d`
- `/config/recorder_db_url.yaml`
- `/config/secrets.yaml`

Admission rejects duplicate volume names, duplicate mount paths, mounts that do
not reference a declared additional volume, volumes with zero or multiple
sources, and collisions with operator-managed volumes, paths, or device mounts.

!!! warning
    Volumes can grant access beyond the container image. A `secret` exposes
    credentials, `hostPath` exposes the node filesystem, and CSI drivers run
    with cluster-specific privileges. A `projected` volume can also expose a
    service account token. Apply least privilege to volume contents, the Home
    Assistant service account, CSI drivers, and token audiences and lifetimes.

If the pod remains pending with `FailedMount`, inspect the pod events:

```sh
kubectl describe pod -n home-assistant -l app.kubernetes.io/instance=home
kubectl get events -n home-assistant --sort-by=.lastTimestamp
```

Check that the referenced object is in the correct namespace, the CSI driver is
installed and registered, and the Home Assistant service account has any RBAC
required by the driver. For cert-manager CSI, also inspect the corresponding
`CertificateRequest` and cert-manager logs.

## Choose how the Service is exposed

Controls the Kubernetes Service created for the HA pod.

```yaml
spec:
  service:
    type: ClusterIP      # ClusterIP | NodePort | LoadBalancer
    port: 8123
```

## Expose over an Ingress

Optional Ingress resource.

```yaml
spec:
  ingress:
    enabled: true
    host: ha.example.com
    ingressClassName: nginx
    tls:
      secretName: ha-tls
```

For a certificate on that Ingress, and for the Gateway API alternative, see
[expose an instance with TLS](expose-with-tls.md).

## Set resource requests and limits

CPU and memory requests/limits for the HA container.

```yaml
spec:
  resources:
    requests:
      cpu: "100m"
      memory: "256Mi"
    limits:
      cpu: "1000m"
      memory: "1Gi"
```

## Use host networking for LAN device discovery

Enables host networking for mDNS/SSDP/DHCP device discovery on the local LAN. Off by default.

```yaml
spec:
  hostNetwork: true
```

!!! warning
    `hostNetwork: true` binds HA directly to the node's network interface. Use only on single-node clusters or when LAN device discovery is required.

    It also weakens `spec.alpha.networkPolicy.enabled` (see below): NetworkPolicy operates on pod IPs, so it does not restrict traffic arriving via the host's network interface. Combining both gives only partial isolation.

    The configuration-checksum sidecar listens on TCP 8099 by default. If a node process already uses that port, set `configChecksumPort` in the Helm values (the operator passes it as `CONFIG_CHECKSUM_PORT`); the sidecar, checksum client and NetworkPolicy switch together.

## Control where the pod runs

Controls where the Home Assistant pod is eligible to run and how it's treated under resource contention, using Kubernetes' own scheduling primitives directly — every field is copied verbatim onto the generated pod template. All fields are optional; leaving `spec.scheduling` unset preserves today's freely-schedulable, default-priority behavior exactly.

```yaml
spec:
  scheduling:
    nodeSelector:
      ha-device-node: zigbee
    affinity:
      nodeAffinity:
        preferredDuringSchedulingIgnoredDuringExecution:
          - weight: 1
            preference:
              matchExpressions:
                - key: ha-storage
                  operator: In
                  values: ["nvme"]
    tolerations:
      - key: ha-dedicated
        operator: Equal
        value: "true"
        effect: NoSchedule
    topologySpreadConstraints:
      - maxSkew: 1
        topologyKey: topology.kubernetes.io/zone
        whenUnsatisfiable: ScheduleAnyway
        labelSelector:
          matchLabels:
            app.kubernetes.io/name: home-assistant
    priorityClassName: ha-critical
```

Fields:

- `nodeSelector` (optional): restricts the pod to nodes matching all of these labels — the simplest way to pin the pod to a specific node (see `spec.alpha.devices` below).
- `affinity` (optional): node affinity/anti-affinity and pod affinity/anti-affinity rules, using Kubernetes' own `Affinity` semantics unchanged (`nodeAffinity`, `podAffinity`, `podAntiAffinity`).
- `tolerations` (optional): allows the pod onto nodes with matching taints that would otherwise repel it (e.g. a node pool dedicated to hardware-attached workloads).
- `topologySpreadConstraints` (optional): spreads the pod across topology domains (zones, nodes, or any other node label), using Kubernetes' own `TopologySpreadConstraint` semantics unchanged. `labelSelector` is required by Kubernetes, so the schema rejects a constraint without one. A `HomeAssistant` resource always runs a single pod, so this spreads it relative to other pods matching the selector — e.g. several related `HomeAssistant` instances sharing a label can be kept in different zones.
- `priorityClassName` (optional): assigns a `PriorityClass` to the pod, influencing preemption/eviction order under resource contention. Must name an existing `PriorityClass` — the operator rejects the resource at admission time if it doesn't exist. This admission validation looks up the caller-selected `PriorityClass` name with the operator ServiceAccount (including the narrow cluster-scoped read in namespace-scoped installations), so a `HomeAssistant` writer can distinguish an existing name from a missing one through the admission error without direct `PriorityClass` read access. That existence disclosure is part of this validation contract; contents, enumeration and write access are not granted.

The `HomeAssistant` resource's `SchedulingReady` status condition reports whether the pod's declared constraints are currently satisfiable (mirroring the pod's own `PodScheduled` condition), so an impossible-to-satisfy `nodeSelector`/`affinity`/`topologySpreadConstraints` combination is diagnosable straight from `kubectl describe homeassistant` instead of a generic "not ready".

!!! note
    Kubernetes only evaluates scheduling constraints when a pod is placed — editing `spec.scheduling` on an already-running instance triggers a pod recreation so the new constraint actually takes effect; it does not live-migrate the running pod.

## Restrict network access to the pod (experimental)

!!! note "Alpha"
    Opt-in, off by default. Fields under `spec.alpha` are experimental and may
    change or be removed without a deprecation notice — see
    [what `spec.alpha` means](../explanation/alpha-lifecycle.md).

    If you turn this on, please
    [say how it went](https://github.com/przemekhys/homeassistant-operator/discussions/new/choose)
    — whether it worked is the evidence that decides whether it stays.

When enabled, the operator creates a `NetworkPolicy` restricting ingress to the Home Assistant pod to the same namespace and the operator's own namespace, on the Service port. Egress is left unrestricted — Home Assistant needs broad, unpredictable egress to IoT devices, cloud APIs, and MQTT brokers.

```yaml
spec:
  alpha:
    networkPolicy:
      enabled: true
```

!!! warning
    The operator-namespace ingress peer is only added when the controller knows its own namespace via the `OPERATOR_NAMESPACE` environment variable (set automatically by the shipped manifests). If it is unset, the operator silently omits that peer and only logs a warning — the resulting policy blocks the operator from reaching the HA API, breaking bootstrap, hot-reload, and health checks. Ensure `OPERATOR_NAMESPACE` is set on the controller before enabling this.

## Pass a USB device through to the container (experimental)

!!! note "Alpha"
    Opt-in, off by default. Fields under `spec.alpha` are experimental and may
    change or be removed without a deprecation notice — see
    [what `spec.alpha` means](../explanation/alpha-lifecycle.md).

    If you turn this on, please
    [say how it went](https://github.com/przemekhys/homeassistant-operator/discussions/new/choose)
    — whether it worked is the evidence that decides whether it stays.

Mounts one or more host device nodes (e.g. `/dev/ttyACM0` for a Zigbee/Z-Wave USB coordinator such as a Conbee2 or SkyConnect) into the Home Assistant container, so integrations like Zigbee2MQTT, Z-Wave JS, or ZHA can open the serial port. Each entry is mounted as a `hostPath` volume typed as a character device. Declaring at least one entry sets `privileged: true` on the `home-assistant` container: Kubernetes does not add arbitrary `hostPath` devices to the container's device cgroup, so without it opening the mounted device fails with `Operation not permitted` (`EPERM`) even for root. Only the main container is changed; sidecars keep their own security contexts.

```yaml
spec:
  alpha:
    devices:
      - hostPath: /dev/ttyACM0
        # containerPath defaults to hostPath when omitted
```

Fields per entry:

- `hostPath` (required): the device node's path on the host. Must be an absolute path under `/dev`.
- `containerPath` (optional): the path the device is mounted at inside the container. Defaults to `hostPath`.

!!! warning
    This does **not** by itself pin the pod to the node the device is physically attached to. A USB coordinator only exists on one specific node, so declaring it here is only useful once you've separately pinned the pod there via [`spec.scheduling.nodeSelector`](#control-where-the-pod-runs) (label the node, then match that label). If the declared device isn't present on whichever node the pod lands on, the pod fails to start and the `HomeAssistant` resource's `DevicesReady` status condition names the missing path.

!!! warning
    Access to host devices is an explicit security trade-off: the `home-assistant` container runs with `privileged: true` while any device is declared. It is intended for dedicated Home Assistant instances and the field stays under `spec.alpha` because of this.

## Use a ready-made secrets Secret

Direct reference to a Kubernetes Secret containing a `secrets.yaml` blob. Prefer [`HomeAssistantSecrets`](manage-secrets.md) for managed secret composition.

```yaml
spec:
  secretsFrom:
    name: my-raw-secrets
```

## Every field

This guide shows the fields you need for the task. For the complete list of
`HomeAssistant` fields, with types and defaults, see the
[API reference](../reference/api.md#homeassistantspec).
