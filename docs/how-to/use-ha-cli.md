# Inspect a home with kubectl ha

*For operators — get a read-only status and focused diagnostics for one Home Assistant instance.*

`kubectl-ha` is a single command-line tool that runs both directly and as the `kubectl ha` plugin. It simplifies inspection; it does not replace the operator's security, approvals or durable state. It never applies fixes, creates backups, starts restores or changes resources.

## Prerequisites and installation

- A kubeconfig identity that can read the target `HomeAssistant`, its pods and PVCs, `HomeAssistantConfiguration`, `HomeAssistantSecrets`, synchronization resources and `HomeAssistantMigration` resources. Missing permissions are reported, not bypassed.
- Optional access to read referenced Secret metadata/keys: `doctor` verifies required Secret names and keys when allowed. It never prints Secret values. Without access it reports `unknown`, not success.
- Build or install the binary as `kubectl-ha` on your `PATH`:

```sh
go build -o /usr/local/bin/kubectl-ha ./cmd/kubectl-ha
# or build locally and add the output directory to PATH:
make build-kubectl-ha
export PATH="$PWD/bin:$PATH"
```

Release assets include raw Linux `amd64`/`arm64` binaries named
`kubectl-ha_<version>_linux_<arch>` and archives
`kubectl-ha_<version>_linux_<arch>.tar.gz` containing executable `kubectl-ha`
and this guide. Verify them against the signed `checksums.txt` as described in
[Verify signed releases](verify-signed-releases.md).

kubectl discovers the plugin because the executable is named `kubectl-ha`. Use either form:

```sh
kubectl-ha status home --namespace homes
kubectl ha status home --namespace homes
kubectl-ha doctor home --namespace homes
kubectl ha doctor home --namespace homes
```

## Selecting the home and cluster

Provide exactly one `NAME`: the name of an existing `HomeAssistant` resource. Missing, extra or invalid names are usage errors; the command never silently picks another home.

Common flags for both commands:

| Flag | Meaning |
|------|---------|
| `-n`, `--namespace` | Namespace of the `HomeAssistant`. Defaults to the kubeconfig namespace, then `default` only where no kubeconfig context is available. |
| `--context` | Kubeconfig context. An explicitly invalid context is an error and never falls back to another cluster. |
| `--kubeconfig` | Explicit kubeconfig file. |
| `--request-timeout` | Positive request timeout, default `10s`. |
| `-o`, `--output` | Output format: `text` (default, human-readable) or `json` for automation. |

### JSON report for automation

Both commands accept `-o json` / `--output json` and print the same observations and exit codes as the text report. The JSON document has a stable structure (`status` includes `conditions`, `pods`, `pvcs`, `sync`, `backup`, and `readiness`; `doctor` includes `categories` with `state` and `checks`). Use it when scripts need to inspect readiness or diagnostic results without parsing text:

```sh
kubectl ha status home -n homes -o json | jq '.readiness'
kubectl ha doctor home -n homes --output json | jq '.categories[] | select(.state != "ok")'
```

Exit code `1` still means the report was produced with `not-ready`, `problem` or `unknown` findings; `2` means no report was produced because of usage, configuration or setup errors. Secret values and credential-like error details are not included in either format.

## Reading `status`

`status` shows, in one report:

- Conditions of the `HomeAssistant` resource and whether its status matches the current generation.
- All pods and PVCs selected by the operator's labels for that home.
- Observed Home Assistant API availability and synchronization resources grouped by kind.
- The last observed backup information: when the operator last read it (`observedAt`), the last attempt, the last successful backup archive time and any recorded request. Archive time and observation time are intentionally different fields.
- Three separate readiness assessments: **infrastructure**, **application** and **backup**.

Each assessment is `ready`, `not-ready` or `unknown`. `ready` requires current positive evidence. Missing, forbidden or stale observations produce `unknown` and are listed under unavailable observations. Backup configuration or a historical success alone is not treated as current proof. An unconfigured backup is `not-ready`, not a hidden success.

## Running read-only `doctor`

`doctor` runs seven independent categories:

- `permissions`
- `dependencies`
- `required-secrets`
- `ha-connectivity`
- `versions`
- `mount-conflicts`
- `restore-blockers`

Each category has a state `ok`, `problem` or `unknown`. Problems and unknowns include a reason and a suggested next step; multiple findings are listed separately. A failure in one source does not hide the other checks. `doctor` checks restoration blockers from matching `HomeAssistantMigration` conditions/preflight evidence, including whether linkage by target UID is unambiguous, without treating migration status as authorization to act.

`doctor` may issue a `SelfSubjectAccessReview` to check permissions; that is a non-mutating authorization query. If even that query is denied or unavailable, the permissions result is `unknown`. It does not create port-forwards, read credentials for display, or modify generated/derived objects. Fix configuration through source CRs and Secrets, not manual edits to operator-owned resources.

## Exit codes and limitations

| Code | Meaning |
|------|---------|
| `0` | Complete report with no detected problems: status has all three assessments ready; doctor has all categories `ok`. |
| `1` | Report produced, but contains `not-ready`, `problem` or `unknown`, including partial results. |
| `2` | Usage/configuration error or the home could not be identified; no report for the home was produced. |

Code `0` is not a guarantee that a backup can be restored or that an instance is healthy in every respect. Reports are projections of available observations, not an atomic snapshot. Check `docs/reference/conditions.md` for the meaning of observed conditions and the [troubleshooting guide](troubleshoot.md) for manual next steps.
