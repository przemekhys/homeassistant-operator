# Deploy a Home Assistant instance

*How-to — deploy a basic Home Assistant instance after installing the operator.*

## Prerequisites

- The operator is installed and watches the target namespace.
- A default StorageClass can provision a persistent volume, or you have selected
  a StorageClass for the instance.
- `kubectl` is configured for the target cluster and namespace.

<a id="minimal-example"></a>
## Deploy

Save this manifest as `home.yaml`. It creates a Home Assistant instance and its
required configuration in the current namespace:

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

Choose a Home Assistant version appropriate for your installation and check the
[compatibility reference](../reference/compatibility.md). If there is no default
StorageClass, set `spec.storage.storageClassName` to one available in your
cluster.

!!! warning "Protect persistent data"
    By default, deleting the `HomeAssistant` resource can delete its PVC and,
    depending on the StorageClass reclaim policy, its data. To retain the PVC,
    set `spec.storage.retainPVC: true` and wait for reconciliation before
    deleting the instance. Check `kubectl get pvc home-data -o yaml` and
    confirm that `metadata.ownerReferences` no longer contains the UID shown by
    `kubectl get ha home -o jsonpath='{.metadata.uid}'`. Review any other
    owner references too; they can independently affect PVC garbage collection. See
    [keep the data when the resource is deleted](configure-instance.md#keep-the-data-when-the-resource-is-deleted).

```sh
kubectl apply -f home.yaml
```

The matching `HomeAssistantConfiguration` must exist before or alongside the
`HomeAssistant` resource. Until it does, the operator reports
`WaitingForConfiguration`.

## Verify

```sh
kubectl get ha home
kubectl describe ha home
```

The instance is ready when its `Ready` condition is `True`. If it is not ready,
inspect the condition reason and pod events; see the
[status conditions reference](../reference/conditions.md) and
[troubleshooting guide](troubleshoot.md). `Ready` indicates the workload state,
not that onboarding or bootstrap has completed.

## Next steps

- [Bootstrap the instance](bootstrap-instance.md) or complete Home Assistant
  onboarding.
- [Configure storage, networking and the workload](configure-instance.md).
- [Expose the instance with TLS](expose-with-tls.md).
- Look up all fields in the [API reference](../reference/api.md#homeassistantspec).

<!-- Preserve links to the former configuration sections. -->
<a id="add-labels-and-annotations"></a>
<a id="keep-the-data-when-the-resource-is-deleted"></a>
<a id="deleting-an-instance"></a>
<a id="pin-the-home-assistant-version"></a>
<a id="set-the-timezone"></a>
<a id="choose-storage"></a>
<a id="mount-additional-volumes"></a>
<a id="run-custom-init-containers"></a>
<a id="additional-volume-example"></a>
<a id="choose-how-the-service-is-exposed"></a>
<a id="expose-over-an-ingress"></a>
<a id="set-resource-requests-and-limits"></a>
<a id="use-host-networking-for-lan-device-discovery"></a>
<a id="control-where-the-pod-runs"></a>
<a id="restrict-network-access-to-the-pod-experimental"></a>
<a id="pass-a-usb-device-through-to-the-container-experimental"></a>
<a id="use-a-ready-made-secrets-secret"></a>
<a id="every-field"></a>
These configuration topics are now in
[configure a Home Assistant instance](configure-instance.md).
