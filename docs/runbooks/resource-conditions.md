# Runbook: resource conditions and metrics

*On-call procedure — what to do when an operator condition alert fires. It does not explain the design; see [conditions reference](../reference/conditions.md).*

Every alert below is based on `status.conditions` exposed by the operator's own
gauge. You never need to parse logs or configure a CRD exporter. If the metrics
are missing, that is its own alert — do not read an empty dashboard as healthy.

## First command

Read the stored conditions of the resource named in the alert:

```sh
KIND=homeassistantlabel
NAME=example
NAMESPACE=default
kubectl get "$KIND" "$NAME" -n "$NAMESPACE" -o jsonpath='{range .status.conditions[*]}{.type}={.status} {.reason}: {.message}{"\n"}{end}'
```

`KIND` is the lowercase CRD kind, for example `homeassistantlabel`,
`homeassistantmigration` or `homeassistantdashboard`. The stable `reason` is the
category; `message` carries the context. `observedGeneration` tells you whether
the condition describes the current `metadata.generation`:

```sh
kubectl get "$KIND" "$NAME" -n "$NAMESPACE" -o jsonpath='generation={.metadata.generation} observed={.status.observedGeneration}{"\n"}'
```

If `observed > generation`, the status is ahead of the spec (rare; usually a
rollback). If the condition's `observedGeneration` is lower than
`metadata.generation`, the current spec has not been evaluated yet — wait for
the next reconcile instead of assuming failure.

## `Ready=False`

1. Read the condition (above). Common waiting reasons (`HANotReady`,
   `TokenNotAvailable`, `FloorNotFound`, `DependencyPending`) are transient; the
   operator retries.
2. Confirm the referenced Home Assistant exists and is ready:
   ```sh
   HA_NAME=home
   kubectl get homeassistant "$HA_NAME" -n "$NAMESPACE"
   ```
   A `HomeAssistant` that is itself `Ready=False` explains most dependent
   resources; fix the parent first.
3. Confirm the credentials the controller needs (usually the instance's API
   token Secret) exist and are readable in that namespace.
4. For API-side failures (`*Failed`, `ReconciliationFailed`), the `message`
   names the operation. Re-run the reconcile by touching the spec only if the
   cause is fixed; do not delete the CR to "retry".
5. Escalation: if the same resource is `Ready=False` for more than 30 minutes
   with a non-waiting reason, escalate to the operator owner with the CR YAML
   (`kubectl get ... -o yaml`) and the reason. Include the operator version.

## `Ready=Unknown`

Unknown means "not confirmed", not "failed". It appears when:

- the resource has no `Ready` condition yet (new object, operator just started),
- `Ready` describes an older generation than the current spec,
- a migration or external operation has an uncertain outcome.

Actions:

1. Check whether `metadata.generation` changed recently and wait one reconcile
   cycle.
2. Check the operator pod is running and its status writes succeed:
   ```sh
   OPERATOR_NAMESPACE=homeassistant-operator-system
   kubectl get pods -n "$OPERATOR_NAMESPACE" -l control-plane=controller-manager
   kubectl describe "$KIND" "$NAME" -n "$NAMESPACE" | sed -n '/Conditions:/,/Events:/p'
   ```
3. For migrations, read the phase and route to the migration runbook. Do not
   retry an external operation whose outcome is unknown.
4. Never mark the incident resolved while `Ready=Unknown`; treat it as
   unconfirmed until it becomes `True` or `False` with a reason.

## `Degraded`

`Degraded=True` is reported only where the lifecycle distinguishes an
impairment — credential health on `HomeAssistant`, a failed community repository
install, or a blocked migration. It is not a synonym for "not ready".

1. Read the `Degraded` reason and message (first command).
2. For `HomeAssistant` credential reasons (`CredentialRejected`,
   `RequiresElevatedRole`, …), follow
   [explicit operator-credential recovery](../how-to/recover-operator-credential.md).
3. For repository installs, check `status.lastError` and retry only after the
   source/target issue is fixed.
4. For migrations, `Degraded` accompanies `Blocked`; follow the migration
   runbook and do not resume without the required approval.

## `Reconciling`

`Reconciling=True` is informational. It means the controller is working or
waiting for a dependency. A 30-minute informational alert exists to catch a
stuck dependency, not to page. Check the parent Home Assistant, the API token
Secret and (for migrations) pending approvals. No action is required while
progress is visible.

## Telemetry unavailable

The `HomeAssistantOperatorTelemetryUnavailable` alert means either
`homeassistant_operator_resource_observer_synced` is `0` on some replica or the
series is absent entirely. Resource alerts may be missing. This is not a green
fleet.

1. Is the operator pod running and ready?
   ```sh
   OPERATOR_NAMESPACE=homeassistant-operator-system
   kubectl get pods -n "$OPERATOR_NAMESPACE" -l control-plane=controller-manager
   ```
2. Is the metrics listener enabled and reachable?
   ```sh
   kubectl get svc -n "$OPERATOR_NAMESPACE" | grep metrics
   kubectl get servicemonitor -A | grep homeassistant
   ```
   For Helm, `metrics.enabled` must be true; the chart does not enable it by
   default.
3. Scrape the endpoint with the same credentials Prometheus uses:
   ```sh
   METRICS_SERVICE=homeassistant-operator-controller-manager-metrics-service
   kubectl get --raw "/api/v1/namespaces/$OPERATOR_NAMESPACE/services/$METRICS_SERVICE:https/proxy/metrics" \
     | grep homeassistant_operator_resource
   ```
   With Helm, the Service is `<release>-homeassistant-operator-metrics-service`.
4. Check RBAC: the operator's ServiceAccount needs `create` on `tokenreviews`
   and `subjectaccessreviews` when TLS/auth is enabled, and Prometheus's
   ServiceAccount needs `get` on the `/metrics` non-resource URL. Kustomize
   ships that as the `homeassistant-operator-metrics-reader` ClusterRole; Helm
   renders `<release>-homeassistant-operator-metrics-reader` when
   `metrics.enabled=true`. Bind your scraper explicitly:

   ```sh
   SCRAPER_NS=monitoring
   SCRAPER_SA=prometheus
   kubectl create clusterrolebinding prometheus-metrics-reader \
     --clusterrole=homeassistant-operator-metrics-reader \
     --serviceaccount="$SCRAPER_NS:$SCRAPER_SA"
   ```

5. After the fix, wait for one full observation cycle (15 s) plus the alert's
   `for` period. Confirm `homeassistant_operator_resource_observer_synced` is
   `1` before closing the incident.

## Recovery and closing

A resource recovers when its `Ready` becomes `True` with a stable reason and
`Reconciling` becomes `False`. The alert resolves on the next evaluation after
the series changes; the documented 10-minute `for` window is a damping period,
not an SLO. Do not silence an alert to "resolve" it.

When closing, record:

- the alert name and the resource identity,
- the `reason` that caused it,
- the fix (spec change, dependency restored, credential recovered, telemetry
  repaired),
- whether any series were missing (telemetry) or only the resource was
  unhealthy.
