# Manage Dashboards

`HomeAssistantDashboard` manages one storage-mode Home Assistant dashboard.
The referenced Home Assistant must be bootstrapped so the operator can use its
administrator API token.

## Inline Dashboard

```yaml
apiVersion: ha.homeassistant.io/v1alpha1
kind: HomeAssistantDashboard
metadata:
  name: kitchen
spec:
  homeAssistantRef:
    name: home
  title: Kitchen
  urlPath: dash-kitchen
  inline: |
    title: Kitchen
    views:
      - title: Overview
        cards: []
```

Changing `inline` replaces the complete configuration of the same dashboard.
Deleting the resource removes that dashboard only.

## ConfigMap Source

```yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: dashboards
data:
  kitchen.yaml: |
    title: Kitchen
    views: []
---
apiVersion: ha.homeassistant.io/v1alpha1
kind: HomeAssistantDashboard
metadata:
  name: kitchen
spec:
  homeAssistantRef:
    name: home
  title: Kitchen
  urlPath: dash-kitchen
  configMapKeyRef:
    name: dashboards
    key: kitchen.yaml
```

Only changes to the selected ConfigMap key update the dashboard.

## Default Dashboard

Set `defaultDashboard: true` to manage the storage dashboard at the `lovelace`
path. This is explicit because it replaces the primary dashboard configuration.

```yaml
spec:
  homeAssistantRef:
    name: home
  title: Home
  defaultDashboard: true
  inline: |
    views: []
```

If nobody has saved the default dashboard in this Home Assistant before, the
operator saves it and restarts Home Assistant once, because Home Assistant only
registers it at startup. Until then the resource is `Ready=False` with reason
`WaitingForHomeAssistant`, or `HomeAssistantUnavailable` while Home Assistant is
down. Later edits do not restart Home Assistant. This needs
Home Assistant 2026.2 or newer.

At that restart Home Assistant also makes it the page that opens by default,
unless another default was chosen before. The operator does not change that
choice; users can change it in Home Assistant at any time, without a restart.

YAML-mode, built-in, and per-user dashboards are not supported.
