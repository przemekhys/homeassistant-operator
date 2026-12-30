# Manage configuration.yaml declaratively

*How-to — describe Home Assistant's `configuration.yaml` as a Kubernetes resource. Assumes a running instance.*


## Prerequisites

- A running Home Assistant instance ([deploy one](deploy-instance.md))

## Example

```yaml
apiVersion: ha.homeassistant.io/v1
kind: HomeAssistantConfiguration
metadata:
  name: home
spec:
  homeAssistantRef:
    name: home
  reloadStrategy: auto
  configuration: |
    homeassistant:
      name: My Home
      latitude: 52.237703
      longitude: 20.989075
      unit_system: metric
      currency: PLN
      country: PL
      time_zone: Europe/Warsaw

    default_config:

    logger:
      default: info
      logs:
        homeassistant.components.mqtt: warning
```

## Auto-include

The operator automatically appends the following lines to `configuration.yaml` if they are missing:

```yaml
automation: !include automations.yaml
scene: !include scenes.yaml
script: !include scripts.yaml
```

These lines are required for Home Assistant to load resources managed by `HomeAssistantAutomation`, `HomeAssistantScene`, and `HomeAssistantScript`. You do not need to add them manually.

## How changes reach the running pod

The operator applies changes according to `reloadStrategy`. For the decision
and how the operator checks that the updated file is available, see
[hot reload versus restart](../explanation/reload-vs-restart.md#how-the-decision-is-made).

The configuration-checksum sidecar uses TCP port 8099 by default. If
`hostNetwork: true` and a process on the node already uses that port, set
`configChecksumPort` in the Helm values. The sidecar, checksum client and
NetworkPolicy use the selected port.

## Clean up removed helpers

Helpers declared inline in `spec.configuration` — `input_boolean`, `input_number`,
`input_text`, `input_select`, `input_datetime`, `input_button`, `timer`,
`counter`, and `template` — have no CRD. Removing one from the YAML removes the
entity from Home Assistant after a reload, but Home Assistant keeps the old entry
in its entity registry, where the entity remains visible as `unavailable`.

Set `spec.pruneOrphanedHelpers: true` to let the operator remove those registry
entries. It is disabled by default.

```yaml
spec:
  pruneOrphanedHelpers: true
  configuration: |
    input_boolean:
      guest_mode:
```

Pruning is deliberately narrow:

- only helper platforms are considered, matched by both platform and unique ID;
- entities that belong to an integration config entry (for example MQTT, SUPLA,
  Shelly, or a helper created in the UI) are never removed;
- an entry is removed only when the entity is `unavailable` or `unknown`; an
  entity that is still live is kept and retried on a later reconcile;
- helper definitions loaded through `!include` are not interpreted, so the
  operator never guesses which entities that file contains.

The operator records the helper references it has seen in the
`ha.homeassistant.io/helper-entity-refs` annotation so cleanup still works after
a controller restart. Removing that annotation only resets the cleanup baseline.

## HTTP configuration on Home Assistant 2026.8+

Home Assistant 2026.8 moved the `http` integration out of `configuration.yaml`
into its own store, managed from the UI under **Settings → System → Network**.
The YAML `http:` block is ignored after Home Assistant's one-time import, and
stops working entirely in Home Assistant 2027.2.0.

You keep writing `http:` in `spec.configuration` exactly as before — nothing in
your resource changes. On a Home Assistant that supports the new API the operator:

- applies the `http:` section (plus its default `trusted_proxies` /
  `use_x_forwarded_for` for Ingress/Gateway-exposed instances) through that API;
- **omits `http:` from the generated `configuration.yaml`**, so Home Assistant
  does not raise a "remove the http: block" repair issue;
- reports which channel it used in `status.httpConfigSource` (`Api` or `Yaml`)
  and whether it took effect in the `HTTPConfigReady` condition.

On older Home Assistant the `http:` block still goes into `configuration.yaml`
as it always has. Switching Home Assistant versions in either direction is
picked up automatically, with no operator restart.

While Home Assistant is unreachable the operator keeps using the last channel in
`status.httpConfigSource`, and checks again once Home Assistant answers.

!!! warning "The resource is the source of truth"
    The operator enforces the `http` configuration from the resource. A change
    made in the Home Assistant UI (Settings → System → Network) to a setting the
    resource covers is **reverted on the next reconcile** — even though Home
    Assistant itself points you at that UI. Edit `spec.configuration`, not the
    Home Assistant UI, for these settings. The operator never confirms a pending
    change it did not send, so a change you start in the UI is left for you (or
    Home Assistant's 5-minute auto-revert) to resolve.

    If your `http:` section is an `!include` of a separate file, the operator
    cannot read it to deliver via the API — it stays in `configuration.yaml` and
    Home Assistant's warning remains until you inline the keys.

## Verify

```sh
kubectl get haconfig home
```
```
NAME   HOMEASSISTANT   STRATEGY   READY   AGE
home   home            auto       True    10m
```

```sh
kubectl describe haconfig home
```
```
Status:
  Config Hash:          sha256:abc123...
  Last Reload Time:     2026-04-23T10:00:00Z
  Last Reload Method:   hot-reload
  Last Error:           <none>
  Observed Generation:  3
```

## Force a reload strategy

<a id="multiple-strategy-examples"></a>
Set `spec.reloadStrategy` to `auto` (the default), `hot-reload`, or `restart`.
For example, to restart the instance when configuration changes:

```yaml
spec:
  reloadStrategy: restart
```

Use `auto` unless you need to choose a strategy explicitly. Forced
`hot-reload` cannot apply changes that require a restart; use `auto` or
`restart` for those changes. See
[hot reload versus restart](../explanation/reload-vs-restart.md#how-the-decision-is-made)
for the decision and the [API reference](../reference/api.md#homeassistantconfigurationspec)
for field definitions.

## Turn automatic reloading off

Set `spec.autoReload` to `false` to stop the operator reloading or restarting
Home Assistant when the configuration changes. It defaults to `true`.

```yaml
spec:
  autoReload: false
```

## Every field

This guide shows the fields you need for the task. For the complete list of
`HomeAssistantConfiguration` fields, with types and defaults, see the
[API reference](../reference/api.md#homeassistantconfigurationspec).
