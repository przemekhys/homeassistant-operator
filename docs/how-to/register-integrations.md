# Register integrations

*How-to — register a Home Assistant integration (MQTT, ESPHome, …) without opening its UI. Assumes a running instance.*


## Prerequisites

- A running Home Assistant instance with [bootstrap completed](bootstrap-instance.md) — the operator needs its API token
- The service you are integrating with, reachable from the cluster

## Use cases

- Register MQTT broker after deploying Mosquitto via Helm
- Configure ESPHome, recorder, Generic Camera, or other supported integrations
- Configure integrations whose Config Flow has several forms or a menu
- Adopt an integration that was configured manually in the HA UI

## MQTT example

Create `mqtt-credentials` in the same namespace as the integration resource,
with `username` and `password` keys. Save the following manifest as
`mqtt-integration.yaml`, adjusting the instance name and broker address:

```yaml
apiVersion: ha.homeassistant.io/v1
kind: HomeAssistantIntegration
metadata:
  name: mqtt
spec:
  homeAssistantRef:
    name: home
  domain: mqtt
  configuration:
    broker:
      value: "mosquitto.default.svc.cluster.local"
    port:
      value: "1883"
    username:
      secretKeyRef:
        name: mqtt-credentials
        key: username
    password:
      secretKeyRef:
        name: mqtt-credentials
        key: password
```

Apply it and inspect the result:

```sh
kubectl apply -f mqtt-integration.yaml
kubectl get haint mqtt
kubectl describe haint mqtt
```

`Ready=True` means the operator has created or adopted an entry. Check the
integration in Home Assistant as well. If it is not ready, inspect the condition
reason; see the [conditions reference](../reference/conditions.md#homeassistantintegration).

## Recorder example

```yaml
apiVersion: ha.homeassistant.io/v1
kind: HomeAssistantIntegration
metadata:
  name: recorder
spec:
  homeAssistantRef:
    name: home
  domain: recorder
  configuration:
    db_url:
      secretKeyRef:
        name: database-credentials
        key: db_url
```

## Multi-step Config Flows

For forms and menus requiring multiple answers, see
[configure a multi-step integration](configure-multi-step-integration.md).

<a id="a-form-followed-by-a-form"></a>
<a id="a-menu-followed-by-a-form"></a>
<a id="when-a-step-fails"></a>
<a id="when-the-outcome-is-unknown"></a>
<a id="adopted-entries"></a>
That guide includes examples, recovery from an unknown outcome and the different
handling of adopted entries.

## Reconfiguring

To change the integration configuration, update `spec.configuration` or `spec.steps`. The operator detects the hash change, removes the existing config entry, and runs a new Config Flow. A changed Secret has the same effect. With `spec.steps`, only an entry the operator created is replaced; see [adopted entries](configure-multi-step-integration.md#adopted-entries-and-later-changes).

```sh
kubectl patch haint mqtt --type=merge \
  -p '{"spec":{"configuration":{"port":{"value":"1884"}}}}'
```

!!! warning "The old entry is gone before the new one exists"
    Many integrations refuse a second entry for the same device, so the operator has to
    delete the old entry first. If a step of the new flow then fails, the integration
    is not configured until a later flow succeeds. With `spec.steps` the condition
    message says that the previous entry was removed. Without `spec.steps`,
    this can also remove an adopted entry. Consider a backup before changing
    the configuration.

## Limitations

- A form can contain multiple fields. Without `spec.steps`, the operator submits
  `spec.configuration` to the first step; it cannot generally answer another
  form or a menu. With [`spec.steps`](#multi-step-config-flows), it can answer
  multiple distinct form and menu steps, with at most 10 entries in `spec.steps`.
  A flow that immediately creates an entry needs no answers.
- Each `step_id` can be answered only once per flow. If Home Assistant returns
  to a previously answered step, including when it rejects a form, the operator
  stops that flow rather than submitting another answer.
- In the multi-step path, flow response types other than form, menu,
  `create_entry` and `abort` are not supported. For example, an external
  authorisation or progress step cannot be completed by the operator. Device
  setup requiring interaction outside the flow may still require manual action;
  support depends on the integration's actual flow.
- Generic Camera's `user_confirm` form can be confirmed automatically when its
  schema matches the expected required Boolean `confirmed_ok` field. In the
  multi-step path, an explicit `spec.steps` answer takes precedence.
- Field names must match what Home Assistant expects. `value` and
  `secretKeyRef` provide text; `jsonValue` is decoded as JSON and
  `fileSecretKeyRef` uploads a file for a supported field.

## Deleting an integration

Deleting the resource can also remove the integration entry and its entities
from Home Assistant. Consider a backup before proceeding.

- With `spec.steps`, the operator removes the entry only if it created it.
  Adopted entries and entries with an unknown origin remain.
- Without `spec.steps`, the operator can also remove an adopted entry.

```sh
kubectl delete haint mqtt
```

If Home Assistant is unavailable, the Kubernetes resource can still be removed
while the integration entry remains. Check Home Assistant to confirm the result.

## Verify

```sh
kubectl get haint mqtt
```
```
NAME   HOMEASSISTANT   DOMAIN   READY   AGE
mqtt   home            mqtt     True    5m
```

```sh
kubectl describe haint mqtt
```
```
Status:
  Entry ID:     abc123def456
  Config Hash:  sha256:...
  Conditions:
    Ready: True (reason: IntegrationConfigured)
```

## Supply values, files, or Secrets

Key-value map of configuration values passed to the Config Flow. Each value is either:

- **Plain text**: `value: "some-string"`
- **Secret reference**: `secretKeyRef`, resolved as text from a Kubernetes Secret at reconcile time
- **File Secret reference**: `fileSecretKeyRef`, uploaded from a Kubernetes Secret only for fields whose Config Flow accepts a file

```yaml
configuration:
  broker:
    value: "mosquitto.default.svc.cluster.local"
  password:
    secretKeyRef:
      name: mqtt-credentials
      key: password
```

For MQTT mutual TLS, keep the certificate material in a Secret and reference
the certificate, private key, and CA file separately. The Secret key name is
used as the uploaded filename unless `fileName` is set.

```yaml
apiVersion: v1
kind: Secret
metadata:
  name: mqtt-tls
type: Opaque
stringData:
  client.crt: "<PEM-ENCODED-CLIENT-CERTIFICATE>"
  client.key: "<PEM-ENCODED-CLIENT-PRIVATE-KEY>"
  ca.crt: "<PEM-ENCODED-CA-CERTIFICATE>"
---
apiVersion: ha.homeassistant.io/v1
kind: HomeAssistantIntegration
metadata:
  name: mqtt-tls
spec:
  homeAssistantRef:
    name: home
  domain: mqtt
  configuration:
    client_cert:
      fileSecretKeyRef:
        name: mqtt-tls
        key: client.crt
    client_key:
      fileSecretKeyRef:
        name: mqtt-tls
        key: client.key
    certificate:
      fileSecretKeyRef:
        name: mqtt-tls
        key: ca.crt
```

The operator rejects a file reference for a field that does not accept files,
or an unsafe `fileName`, before submitting the Config Flow. Updating the
referenced Secret reconfigures the integration.

## Every field

This guide shows the fields you need for the task. For the complete list of
`HomeAssistantIntegration` fields, with types and defaults, see the
[API reference](../reference/api.md#homeassistantintegrationspec).
