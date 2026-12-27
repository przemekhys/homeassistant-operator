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

```yaml
# 1. Deploy broker (e.g. via Helm)
# helm install mosquitto eclipse-mosquitto/mosquitto

# 2. Register integration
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

Some integrations ask more than one question: a first form chooses a connection
type, or a menu chooses how to sign in, and the next form asks for the details.
Answer these steps in `spec.steps`, keyed by the `step_id` Home Assistant reports:

- a **menu** step takes `menuOption`, the option to choose;
- a **form** step takes `configuration`, with the same value types as
  `spec.configuration` (`value`, `jsonValue`, `secretKeyRef`, `fileSecretKeyRef`).
  A form step with neither field submits a form that has no fields.

`spec.configuration` answers the first step, whatever its `step_id`. You can answer
the first step in `spec.steps` instead, but not in both: the API server rejects a
non-empty `configuration` next to a step called `user`, the usual first step, and
the operator reports the conflict for any other name.

The step IDs and field names come from the integration's Config Flow. To find
them, start the flow by hand with the REST API and read `step_id`, `type`,
`data_schema` and `menu_options` from each response:

```sh
curl -s -X POST -H "Authorization: Bearer <TOKEN>" -H "Content-Type: application/json" \
  -d '{"handler": "unifiprotect"}' https://<HA_HOST>/api/config/config_entries/flow
```

Delete the flow afterwards with
`curl -s -X DELETE -H "Authorization: Bearer <TOKEN>" https://<HA_HOST>/api/config/config_entries/flow/<FLOW_ID>`.

### A form followed by a form

The Omnik Inverter integration first asks for the connection type, then for the
TCP settings. Numeric fields take a `jsonValue` so Home Assistant receives a number:

```yaml
apiVersion: ha.homeassistant.io/v1
kind: HomeAssistantIntegration
metadata:
  name: omnik-inverter
spec:
  homeAssistantRef:
    name: home
  domain: omnik_inverter
  steps:
    - stepId: user
      configuration:
        type:
          value: TCP
    - stepId: setup_tcp
      configuration:
        name:
          value: Omnik
        host:
          value: "192.0.2.10"
        serial:
          jsonValue: "123456789"
```

### A menu followed by a form

UniFi Protect opens with a menu that chooses between a full login and an API
key, then asks for the console's details:

```yaml
apiVersion: ha.homeassistant.io/v1
kind: HomeAssistantIntegration
metadata:
  name: unifiprotect
spec:
  homeAssistantRef:
    name: home
  domain: unifiprotect
  steps:
    - stepId: user
      menuOption: full
    - stepId: full
      configuration:
        host:
          value: "192.0.2.1"
        port:
          jsonValue: "443"
        verify_ssl:
          jsonValue: "false"
        username:
          value: homeassistant
        password:
          secretKeyRef:
            name: unifi-credentials
            key: password
        api_key:
          secretKeyRef:
            name: unifi-credentials
            key: api-key
```

### When a step fails

The `Ready` condition names the step and the error keys Home Assistant returned,
for example `Home Assistant rejected config flow step "setup_tcp": base=cannot_connect`.
Free text is withheld, because it can contain submitted values; look in the Home
Assistant log for it.

Each step is submitted once per flow. If Home Assistant asks for the same step
again, or for one that `spec.steps` does not list, the operator aborts the flow and
starts a new one after 30 seconds. The delay doubles with every failure, up to one
hour. Changing the spec or a referenced Secret tries again at once.

### When the outcome is unknown

If the connection is lost after a step was submitted, or no answer arrives within two
minutes, Home Assistant may or may not have created the config entry. The operator then reports
`ConfigFlowOutcomeUnknown` and stops: it neither repeats the flow nor adopts an entry.

1. Look in Home Assistant under **Settings → Devices & services** for a new entry.
2. Delete that entry if you want the operator to create its own. Leave it if you want
   the operator to adopt it.
3. Change the spec or a referenced Secret, or delete and re-create the
   `HomeAssistantIntegration`. The operator then continues.

### Adopted entries

If the domain already has one config entry that no other `HomeAssistantIntegration`
holds, the operator adopts it instead of running a flow. With several it does not
choose, and reports `AdoptionAmbiguous`.

`status.entryOrigin` shows whether an entry was `Created` by the operator or
`Adopted`. With `spec.steps`, the operator never deletes an entry it did not create,
which includes entries recorded before `entryOrigin` existed:

- When the configuration changes, it keeps the entry and reports `AdoptedEntryKept`.
  Delete the entry in Home Assistant to let the operator create a new one, or revert
  the change.
- When you delete the `HomeAssistantIntegration`, the entry stays in Home Assistant.

This protection only applies while `spec.steps` is set. Without it, the operator
replaces and deletes adopted entries too.

## Reconfiguring

To change the integration configuration, update `spec.configuration` or `spec.steps`. The operator detects the hash change, removes the existing config entry, and runs a new Config Flow. A changed Secret has the same effect. With `spec.steps`, only an entry the operator created is replaced; see [adopted entries](#adopted-entries).

```sh
kubectl patch haint mqtt --type=merge \
  -p '{"spec":{"configuration":{"port":{"value":"1884"}}}}'
```

!!! warning "The old entry is gone before the new one exists"
    Many integrations refuse a second entry for the same device, so the operator has to
    delete the old entry first. If a step of the new flow then fails, the integration
    is not configured until a later flow succeeds. With `spec.steps` the condition
    message says that the previous entry was removed.

## Limitations

- Config Flows made of forms and menus are supported, through `spec.configuration`
  and [`spec.steps`](#multi-step-config-flows). Generic Camera's `user_confirm`
  preview step is confirmed automatically.
- Flows that ask for the same step more than once, such as "add another device", are
  not supported: `spec.steps` holds one answer per `step_id`
- Steps that wait on something outside the flow, such as an OAuth login, a progress
  step, or physical device interaction (ZHA, Zigbee2MQTT), are not automatable
- The operator passes `spec.configuration` values as-is; field names must match what HA expects for that domain

## Deleting an integration

```sh
kubectl delete haint mqtt
```

The finalizer calls `DELETE /api/config/config_entries/entry/{entryID}` before removing the CR. With `spec.steps`, it does so only for an entry the operator created. If HA is unavailable, the finalizer completes anyway (best-effort).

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
