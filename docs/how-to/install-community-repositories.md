# Install HACS-compatible extensions

*How-to — install a community integration, theme, plugin, script or template into an instance. Assumes a running instance.*

`HomeAssistantCommunityRepository` is a stable `v1` resource. Use
`ha.homeassistant.io/v1` for every manifest.

This installs extensions that follow the [HACS](https://hacs.xyz/) repository
layout, without HACS itself being installed and without anyone clicking through
its UI. The operator fetches the repository at a ref you pin, checks that its
structure matches the category you declared, and materialises the files into the
instance's configuration volume.

## Prerequisites

- A running Home Assistant instance with [bootstrap completed](bootstrap-instance.md) — the operator needs its API token
- The GitHub repository in `owner/repo` form, and the exact tag, branch or commit you want

## Install a theme

```yaml
apiVersion: ha.homeassistant.io/v1
kind: HomeAssistantCommunityRepository
metadata:
  name: my-custom-theme
  namespace: default
spec:
  homeAssistantRef:
    name: home
  category: theme
  repository: someuser/some-hacs-theme
  ref: v2.1.0
```

```sh
kubectl apply -f theme.yaml
```

`ref` is required and is never resolved for you. The operator does not track a
"latest" release: an extension only changes version when you change this field,
which is what makes a rollback a `git revert` rather than an investigation.

## Categories

| `category` | What it installs | How it becomes active |
|------------|------------------|-----------------------|
| `integration` | A custom component under `custom_components/` | Requires a restart of the Home Assistant pod |
| `plugin` | A Lovelace frontend resource | Registered as a Lovelace resource, no restart |
| `theme` | A theme file | Theme reload, no restart |
| `python_script` | A Python script | Python-script reload, no restart |
| `template` | A custom Jinja template | Template reload, no restart |

`appdaemon` and `netdaemon` repositories are rejected: they need a separate
runtime that this operator does not deploy.

Only `integration` costs you a restart. The operator triggers it by changing a
hash annotation on the StatefulSet, the same mechanism a configuration change
uses — see [hot reload versus restart](../explanation/reload-vs-restart.md).

## Plugin release assets

Use `spec.source` to select how content is installed:

| `source` | Behavior |
|----------|----------|
| `auto` (default) | For plugins, prefer a matching exact-tag release asset, then fall back to the source archive. Other categories use the archive. |
| `archive` | Use only the source archive, preserving the existing file lookup rules. Make no release API requests. |
| `release` | Require a matching exact-tag JavaScript release asset. Supported only for plugins; no archive fallback. |

The operator selects one JavaScript asset: the `filename` basename from
`hacs.json`, or a filename HACS derives from the repository name, including
`<repository>-bundle.js`. It never substitutes the latest release or another
tag. Branches and commits remain usable through archive fallback in `auto`, or
explicitly through `archive`. The source archive is still fetched to inspect
repository metadata, including in `release` mode.

In `auto`, `content_in_root: true` in `hacs.json` keeps archive-only resolution.
Explicit `release` overrides that hint. Explicit relative filenames such as
`dist/example-card.js` remain archive paths; they cannot match release assets.
Only the selected file is installed; ZIP assets and companion files are not yet
supported.

The default is release-first, including for existing plugins on their next
validation. Set `source: archive` to retain archive selection when both are available.
Missing releases or matching assets permit automatic archive fallback; network
errors, rate limits, and invalid metadata fail the attempt instead. Release
lookup uses the unauthenticated GitHub API and respects server-requested retry
delays.

You can change the source without changing `ref`:

```sh
kubectl patch hacr my-custom-plugin --type=merge -p '{"spec":{"source":"archive"}}'
```

The sidecar installs desired files before removing old targets. If any install
fails, cleanup is deferred for that sync cycle, including cleanup of unrelated
deleted repositories. Cleanup resumes once all desired installs succeed or the
failing repository is removed.

## Update to a newer version

Change `ref` and apply again:

```sh
kubectl patch hacr my-custom-theme --type=merge -p '{"spec":{"ref":"v2.2.0"}}'
```

`status.installedVersion` is updated after repository validation and Home Assistant
activation. For plugins using storage-managed dashboards, activation confirms
Lovelace resource registration. YAML-managed dashboards require manual resource
registration. In either case, `installedVersion` does not confirm that the sidecar
has downloaded the requested file or version.

## What cannot be changed

`spec.homeAssistantRef` and `spec.category` are immutable after creation; the API
server rejects the change rather than the operator failing later. To move an
extension to another instance, or to reinstall it under a different category,
delete the resource and create a new one.

## Verify

```sh
kubectl get hacr my-custom-theme
```
```
NAME              HOMEASSISTANT   CATEGORY   PHASE       VERSION   READY   AGE
my-custom-theme   home            theme      Installed   v2.1.0    True    2m
```

`PHASE` walks `Pending → Validating → Installing → Installed`. If it stops at
`Failed`, the reason is in the status:

```sh
kubectl get hacr my-custom-theme -o jsonpath='{.status.lastError}'
```

The [status conditions reference](../reference/conditions.md#homeassistantcommunityrepository)
lists what each reason means; the common ones are `RepositoryUnreachable` (the
ref does not exist), `CategoryMismatch` (the repository declares a different
category than you did) and `TargetConflict` (another resource already installs
the same thing into the same instance).

## Remove an extension

```sh
kubectl delete hacr my-custom-theme
```

The operator removes the installed files before letting Kubernetes delete the
resource. Removal is best-effort: if Home Assistant is unreachable the resource
still deletes, so a broken instance cannot leave you with a stuck object.

## Every field

This guide shows the fields you need for the task. For the complete list of
`HomeAssistantCommunityRepository` fields, with types and defaults, see the
[API reference](../reference/api.md#homeassistantcommunityrepositoryspec).
