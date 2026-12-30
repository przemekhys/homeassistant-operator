# Configure a multi-step integration

*How-to — answer a Home Assistant Config Flow with multiple forms or a menu.*

## Before you begin

You need a running, bootstrapped Home Assistant instance and a reachable
integration service. See [register integrations](register-integrations.md) for
the basic resource and value sources.

Check the integration's Config Flow for its step IDs, menu choices and field
names. They depend on the integration and its version; adjust the examples
below to match your flow. See Home Assistant's
[data entry flow documentation](https://developers.home-assistant.io/docs/data_entry_flow_index/).

The operator can answer forms and menus with distinct step IDs. A flow that
repeats a step or returns an external authorisation or progress step cannot be
completed this way. Device setup that requires interaction outside the flow may
still need manual action; support depends on the integration's actual flow.

## Supply the answers

Add an answer in `spec.steps` for each step, using the step ID reported by Home
Assistant. Answer the first step either there or in `spec.configuration`, not
both. For field definitions and limits, see the
[API reference](../reference/api.md#homeassistantintegrationspec).

### A form followed by a form

This example answers a connection-type form followed by a TCP settings form:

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

This example selects a login method and answers the following form. Create the
referenced Secret first, in the same namespace as the resource:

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
          jsonValue: "true"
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

Save the selected manifest to a file, apply it with `kubectl apply -f`, and
check `kubectl describe haint <name>` for `Ready` and
its reason. A `Ready=True` result indicates that an entry was created or adopted;
check the integration in Home Assistant as well.

## Resolve a failed step

`Ready` names the step and error keys returned by Home Assistant, for example
`base=cannot_connect`. Free text is withheld because it can contain submitted
values. Check the Home Assistant log for details.

Each step is submitted once per flow. If Home Assistant repeats a step or asks
for one absent from `spec.steps`, the operator aborts the flow and retries after
30 seconds; the delay doubles up to one hour. A spec or referenced Secret change
starts a new attempt immediately. Correct the answer or dependency before retrying.

## Resolve an unknown outcome

If a submitted step loses its connection or times out (two minutes by default),
Home Assistant may have
created the entry. The operator reports `ConfigFlowOutcomeUnknown` and does not
repeat the flow or adopt an entry until the attempt is reset.

1. Check **Settings → Devices & services** in Home Assistant for the entry.
2. Decide whether to retain it for adoption or remove it so the operator can
   create a new entry. Removing an integration also removes its config entry and
   entities; preserve a recovery point and confirm the effect before deleting it.
3. After resolving the outcome, change the spec or a referenced Secret, or
   delete and recreate the `HomeAssistantIntegration`, to allow a new attempt.
   The operator may adopt a single unclaimed entry; multiple candidates produce
   `AdoptionAmbiguous`.

These steps are for creating an entry. If the outcome of a change to an existing
entry is unknown, see
[when Home Assistant refuses the change](register-integrations.md#when-home-assistant-refuses-the-change).

## Adopted entries and later changes

`status.entryOrigin` distinguishes `Created` from `Adopted`. When the
configuration changes, the operator
[changes the entry in place](register-integrations.md#reconfiguring) if Home
Assistant supports that for the changed fields; this includes adopted entries.
Otherwise, with `spec.steps`, it keeps an adopted entry, or one with an unknown
origin, as it is and reports `AdoptedEntryKept`. Revert the change or
deliberately remove the Home Assistant entry if you want a new one created.
Deleting the Kubernetes resource also leaves such an entry in Home Assistant.

Adoption does not compare or change settings. The first later change submits
every value from the spec that the reconfigure form has, so it can also
overwrite settings that already differed.

**Without `spec.steps`, this protection does not apply:** a change that is not
possible in place, or deleting the resource, can delete an adopted entry. See
[reconfiguring an integration](register-integrations.md#reconfiguring).
