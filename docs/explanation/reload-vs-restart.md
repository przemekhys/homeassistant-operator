# Hot reload versus restart

*Explanation — which configuration changes restart the Home Assistant pod, and why the line is drawn where it is. Nothing here needs a cluster.*

Restarting Home Assistant costs a minute of downtime for every automation, every
integration and every device connection it holds. Reloading a single component
costs nothing noticeable. The operator therefore tries to reload rather than
restart — but only where Home Assistant itself supports reloading that component
at runtime. The list below is not a policy the operator invented; it mirrors what
Home Assistant can genuinely apply without a restart.

## How the decision is made

When `reloadStrategy: auto` is set, the operator parses the YAML diff between the old and new configuration:

- **Hot-reload** (no restart): `automation`, `script`, `scene`, `input_boolean`, `input_button`, `input_number`, `input_select`, `input_text`, `input_datetime`, `timer`, `counter`, `zone`, `person`. Each section is applied through its own Home Assistant reload service. Changes to the non-critical keys of `homeassistant:` (for example `latitude`, `longitude`, `customize`) use `homeassistant.reload_core_config`.
- **`homeassistant.reload_all`**: `template` and `group`. That service reloads every domain that supports a reload action (including templates and groups) together with the core configuration, so it covers both sections without a restart.
- **Restart** (rolling restart): the `homeassistant:` keys `name`, `time_zone` and `auth_providers`, new or removed integrations, and any other top-level key without a reload service. `http:` also requires a restart **on the YAML delivery path** (older Home Assistant); on the API path Home Assistant restarts its own process when needed and the operator does not roll the pod.

Before calling any reload service, the operator reads `/config/configuration.yaml` from the running pod and compares its SHA-256 checksum with the generated ConfigMap content. A reload is issued only when they match, so Home Assistant can never re-read the previous file while the operator reports success. If kubelet has not propagated the update in time, `auto` falls back to a restart.

The generated file is delivered through a directory-mounted ConfigMap, with `/config/configuration.yaml` as a symlink into that directory. Unlike a `subPath` file mount, this lets kubelet refresh the file in a running pod without a restart.

If a single change also touches a section that has no reload service, the operator
restarts (safer path).

## Why not always restart

A restart is the simple answer, and it always works. It also costs a minute
during which no automation fires, no sensor is recorded and no integration is
connected — for a change as small as adding one logger line. On a Raspberry Pi
that minute is closer to two.

## Why not always reload

Equally simple, equally wrong. Home Assistant cannot apply a change to
`homeassistant:` or to most integrations without restarting, and reloading
anyway would leave the process running with a configuration that no longer
matches the file. A silently stale instance is worse than a minute of downtime,
because you find out about it much later.

So the operator parses the diff and picks per change. When one change touches
both categories it restarts, because the cost of being wrong in that direction is
a minute, and in the other direction it is a configuration nobody can trust.

## See also

- [Manage configuration](../how-to/manage-configuration.md) — the task itself,
  including `reloadStrategy` if you want to force one behaviour.
- [The reconciliation model](reconciliation-model.md) — why a change that cannot
  be applied yet results in a retry rather than an error.
