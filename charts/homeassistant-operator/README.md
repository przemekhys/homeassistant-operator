# homeassistant-operator

![Version: 1.1.0](https://img.shields.io/badge/Version-1.1.0-informational?style=flat-square) ![Type: application](https://img.shields.io/badge/Type-application-informational?style=flat-square) ![AppVersion: 1.1.0](https://img.shields.io/badge/AppVersion-1.1.0-informational?style=flat-square)
A Kubernetes operator for deploying and managing Home Assistant instances with declarative configuration, zero-touch bootstrap, and GitOps-ready automations.
**Homepage:** <https://przemekhys.github.io/homeassistant-operator/>
## Maintainers

| Name | Email | URL |
| ---- | ------ | --- |
| przemekhys |  | <https://github.com/przemekhys> |
## Source Code

* <https://github.com/przemekhys/homeassistant-operator>
## Requirements

Kubernetes: `>=1.30-0`

## Resource condition metrics

The operator exposes stable gauges derived from `status.conditions` of every
managed CR:

| Metric | Labels | Meaning |
|--------|--------|---------|
| `homeassistant_operator_resource_condition` | `kind`, `namespace`, `name`, `condition`, `status` | One-hot value (`true`/`false`/`unknown`) of a stored condition. Three series per reported condition. |
| `homeassistant_operator_resource_observer_synced` | — | `1` only after a complete snapshot of all 13 managed kinds. `0` means "do not trust an empty dashboard". |

Set `metrics.enabled=true` to serve them. The listener is HTTPS and
authenticated/authorized by default (`metrics.secure=true`); supply
`metrics.tls.secretName` or `metrics.certManager.enabled=true` for a production
certificate. `metrics.serviceMonitor.enabled=true` renders discovery for the
Prometheus Operator. Alert rules and a Grafana dashboard live in
`config/observability/` and need neither log parsing nor a CRD-specific
kube-state-metrics configuration. See
[the conditions reference](https://github.com/przemekhys/homeassistant-operator/blob/main/docs/reference/conditions.md#metrics-reference).

About replicas and high availability: `replicaCount: 1` remains the default.
Setting `highAvailability.enabled=true` with `replicaCount: 3` enables the
supported **operator** HA profile for Helm installations: required per-release
hostname anti-affinity, a `PodDisruptionBudget` with `minAvailable: 2`, bounded
rolling updates and admission served by every ready replica after leader
takeover. It requires three schedulable nodes and an operator image exposing
`/readyz/webhook`. Without enough eligible nodes, replicas can remain `Pending`;
older images without that endpoint remain NotReady. Operator HA is not high
availability of Home Assistant itself.
Every ready replica publishes its own cache-derived snapshot; alert rules and
the dashboard aggregate snapshots conservatively (a problem seen by any replica
is surfaced, and the "ready" view takes the minimum). Do not combine the HA profile with
`metricsNetworkPolicy.enabled` unless your cluster topology is verified:
NetworkPolicy blocked webhook admission in the tested k3s topology. With
`webhook.failurePolicy: Ignore`, a successful write is not proof that admission
validated it. See the [operator high-availability guide](https://github.com/przemekhys/homeassistant-operator/blob/main/docs/how-to/operator-high-availability.md)
for verified scope and limits.

Independent operator releases in the same namespace are not supported: they
contend for the same `a26346d9.homeassistant.io` Lease, so only one release can
reconcile. Separate namespaces isolate Leases but not admission authority:
cluster-scoped migration webhooks match reserved `migration-proxy-*` requests
across namespaces and each release's handler recognizes only its own operator
ServiceAccount, so one release can deny writes allowed by another. Run one
webhook-enabled release per cluster unless admission is explicitly scoped.

## Values

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| affinity | object | `{}` | Affinity rules for the operator pod, e.g. pod anti-affinity to spread replicas across nodes. |
| configChecksumPort | int | `8099` | TCP port used by the per-instance configuration-checksum sidecar. Change it when host networking is enabled and a node process already listens on 8099. |
| fullnameOverride | string | `""` | Override the full generated name of every rendered resource. |
| highAvailability.enabled | bool | `false` | Enable the explicit three-replica operator HA profile. Requires `replicaCount: 3`, three schedulable nodes and an operator image whose `/readyz/webhook` reports handler and local-TLS readiness; adds required per-release hostname anti-affinity, a PodDisruptionBudget with minAvailable=2 and bounded rolling updates. This is operator HA, not Home Assistant HA. |
| image.pullPolicy | string | `"IfNotPresent"` | Image pull policy for the operator container. |
| image.repository | string | `"ghcr.io/przemekhys/homeassistant-operator"` | Operator container image repository. |
| image.tag | string | `"1.1.0"` | Image tag. Defaults to the chart's appVersion when empty. |
| imagePullSecrets | list | `[]` | Image pull secrets for a private registry mirror. The same references are propagated to migration worker Jobs and target-side onboarding proxies; create each Secret in every namespace where a migration can run. |
| metrics.bindAddress | string | `":8443"` | Address the metrics server binds to inside the operator container. |
| metrics.certManager.enabled | bool | `false` | Issue the metrics serving certificate with cert-manager. Requires cert-manager (including its CRDs) to be installed. Ignored when `metrics.tls.secretName` is set. |
| metrics.enabled | bool | `false` | Serve the operator's own metrics endpoint (including the stable `homeassistant_operator_resource_condition` gauge derived from CR conditions). Disabled by default, preserving existing installs. When enabled the endpoint is HTTPS and authenticated/authorized by default; do not disable TLS or auth on a network where untrusted clients can reach it. |
| metrics.networkPolicy.enabled | bool | `true` | Restrict ingress to the metrics port to namespaces labeled `metrics: enabled`. Egress is not restricted (see metricsNetworkPolicy). |
| metrics.port | int | `8443` | Container port that must match bindAddress. |
| metrics.secure | bool | `true` | Serve HTTPS (true) and require Kubernetes authn/authz for every scrape. Setting this to false exposes plaintext, unauthenticated metrics; only do that behind a trusted local network policy. |
| metrics.service.annotations | object | `{}` | Extra annotations for the metrics Service, e.g. for a cloud load balancer. |
| metrics.service.enabled | bool | `true` | Render a Service in front of the metrics endpoint. |
| metrics.service.type | string | `"ClusterIP"` | Service type for the metrics endpoint. |
| metrics.serviceMonitor.bearerTokenFile | string | `"/var/run/secrets/kubernetes.io/serviceaccount/token"` | File inside the Prometheus pod that contains the bearer token used to authenticate the scrape. The chart defaults to the mounted ServiceAccount token path. `bearerTokenFile` is the supported file-based mechanism for a ServiceMonitor; use `authorization.credentials` with a Secret selector if your token is stored in a Secret instead. |
| metrics.serviceMonitor.caKey | string | `"ca.crt"` | Key inside `caSecretName` that holds the CA certificate. |
| metrics.serviceMonitor.caSecretName | string | `""` | Existing Secret (same namespace as the ServiceMonitor) containing the CA bundle that signed the metrics serving certificate. Required when `metrics.secure=true` and `insecureSkipVerify=false`; leave empty only for a self-signed development certificate accepted explicitly below. |
| metrics.serviceMonitor.enabled | bool | `false` | Render a Prometheus Operator ServiceMonitor. Requires the `monitoring.coreos.com` CRDs; the operator does not install Prometheus. |
| metrics.serviceMonitor.insecureSkipVerify | bool | `false` | Skip TLS verification when scraping. Keep false in production and point `caSecretName` at the issuing CA. Set true only for the default in-memory self-signed development certificate. |
| metrics.serviceMonitor.interval | string | `"30s"` | Scrape interval. |
| metrics.serviceMonitor.labels | object | `{}` | Extra labels for the ServiceMonitor so an existing Prometheus selects it. |
| metrics.serviceMonitor.scrapeTimeout | string | `"10s"` | Scrape timeout; keep it below the interval. |
| metrics.tls.certPath | string | `"/tmp/k8s-metrics-server/metrics-certs"` | Mount path for the serving certificate inside the operator container. |
| metrics.tls.secretName | string | `""` | Existing Secret (same namespace) with `tls.crt` and `tls.key`. Leave empty to let controller-runtime generate an in-memory self-signed certificate — convenient for development, not a production trust anchor. Prefer this Secret or `certManager.enabled` in production. |
| metricsNetworkPolicy.enabled | bool | `false` | Restrict ingress to the operator pod: its `/metrics` endpoint to namespaces labeled `metrics: enabled`, and — when `webhook.enabled` is also true — its admission webhook to namespaces labeled `webhook: enabled`. That label governs pod-to-pod callers only: on most clusters the API server's AdmissionReview calls do not originate from the pod network, so the rule neither reaches nor blocks them. Where they are evaluated by the policy, an unlabelled caller is denied — with `webhook.failurePolicy: Ignore` (the default) writes are then admitted unvalidated, and with `Fail` they are rejected outright. Egress is deliberately not restricted, because there is no portable way to address the Kubernetes API server across cluster types and CNIs from a generic chart. Unrelated to `spec.alpha.networkPolicy.enabled` on a HomeAssistant resource, which protects the Home Assistant pod instead. |
| migration | object | `{"execution":{"archiveSize":"1Gi","cliGroups":[],"cliServiceAccounts":[],"cliUsers":[],"enabled":false,"serviceAccount":"migration-worker-backup","workerServiceAccounts":[]}}` | Optional migration execution is disabled by default. The trusted homelab profile does not require the admission webhook; enable it separately when additional admission protection is desired. |
| nameOverride | string | `""` | Override the chart name used in resource names. |
| namespace.create | bool | `false` | Render the release Namespace and label it to enforce the "restricted" Pod Security Standard (version latest). Helm stores its release state in the target namespace, so that namespace must exist before the chart is applied: pass `--create-namespace` (or create it yourself) on the first install. When false (the default), no Pod Security Admission labels are added at all — the operator pod is restricted-compliant either way, see `securityContext`, but the namespace does not enforce it. |
| nodeSelector | object | `{}` | Node selector for the operator pod. Example — pin to ARM64 nodes: `{"kubernetes.io/arch": "arm64"}` |
| podAnnotations | object | `{}` | Extra annotations for the operator pod. |
| podSecurityContext.runAsNonRoot | bool | `true` | Refuse to start the pod if the image would run as root. |
| podSecurityContext.seccompProfile.type | string | `"RuntimeDefault"` | Seccomp profile for the pod. `RuntimeDefault` is required by the "restricted" Pod Security Standard. |
| priorityClassName | string | `""` | PriorityClass for the operator pod, so it is evicted after your workloads rather than before them. |
| replicaCount | int | `1` | Number of operator replicas. Defaults to 1. The supported high-availability profile requires `highAvailability.enabled=true` together with `replicaCount: 3`. |
| resources.limits.cpu | string | `"500m"` | CPU limit for the operator container. |
| resources.limits.memory | string | `"128Mi"` | Memory limit. Raise it if you validate very large community repositories. |
| resources.requests.cpu | string | `"10m"` | CPU request for the operator container. |
| resources.requests.memory | string | `"64Mi"` | Memory request for the operator container. |
| securityContext.allowPrivilegeEscalation | bool | `false` | Forbid gaining more privileges than the parent process. |
| securityContext.capabilities.drop | list | `["ALL"]` | Linux capabilities to drop. All of them, as "restricted" requires. |
| securityContext.readOnlyRootFilesystem | bool | `true` | Mount the container root filesystem read-only. |
| securityContext.runAsGroup | int | `65532` | GID the operator process runs as. |
| securityContext.runAsNonRoot | bool | `true` | Refuse to start the container if it would run as root. |
| securityContext.runAsUser | int | `65532` | UID the operator process runs as. |
| serviceAccount.annotations | object | `{}` | Extra annotations for the ServiceAccount, e.g. for cloud workload identity. |
| serviceAccount.create | bool | `true` | Create the operator's ServiceAccount. Set to false to supply your own. |
| serviceAccount.name | string | `""` | Name of the ServiceAccount. Defaults to the chart fullname when empty. |
| telemetry.traces.auth.secretKey | string | `"authorization"` | Key in `auth.secretName` holding the Authorization header value. |
| telemetry.traces.auth.secretName | string | `""` | Existing Secret containing the complete Authorization header value. Mounted read-only as a file; the value is never rendered in the chart. |
| telemetry.traces.batch.maxExportBatchSize | int | `512` | Maximum spans exported in one batch; must not exceed maxQueueSize. |
| telemetry.traces.batch.maxQueueSize | int | `2048` | Bounded span queue. Spans are dropped when the queue is full; work never waits for the collector. |
| telemetry.traces.batch.scheduleDelay | string | `"5s"` | Maximum time a span waits in the queue before a batch is exported. |
| telemetry.traces.enabled | bool | `false` | Export optional OpenTelemetry traces to an external OTLP collector. Disabled by default; the operator remains fully functional without a collector and readiness never depends on export availability. |
| telemetry.traces.endpoint | string | `""` | OTLP collector endpoint. Never embed credentials in the URL. HTTPS is required unless `insecure` is explicitly enabled for a controlled test. |
| telemetry.traces.exportTimeout | string | `"5s"` | Per-export attempt timeout; must not block reconcile or webhooks. |
| telemetry.traces.insecure | bool | `false` | Explicit insecure plaintext opt-in for a controlled test only. |
| telemetry.traces.protocol | string | `"grpc"` | OTLP transport: `grpc` or `http/protobuf`. For `http/protobuf` the endpoint must include the trace path, for example `/v1/traces`. |
| telemetry.traces.sampler.ratio | float | `0.1` | Parent-based trace-id ratio sampler from 0 (none) to 1 (all). |
| telemetry.traces.shutdownTimeout | string | `"5s"` | Fresh bounded context for flushing on graceful shutdown. |
| telemetry.traces.tls.caSecretKey | string | `"ca.crt"` | Key in `tls.caSecretName` holding the CA certificate. |
| telemetry.traces.tls.caSecretName | string | `""` | Existing Secret in the release namespace containing the CA bundle. |
| tolerations | list | `[]` | Tolerations for the operator pod. |
| topologySpreadConstraints | list | `[]` | Topology spread constraints for the operator pod, e.g. spreading across zones with `topologyKey: topology.kubernetes.io/zone`. |
| watchNamespaces | list | `[]` | Namespaces the operator watches for Home Assistant resources. Empty means ALL namespaces, which requires a cluster-wide ClusterRoleBinding and is deprecated. Listing namespaces creates per-namespace RoleBindings instead — least privilege. The operator's own namespace is NOT included automatically; add it explicitly if you run Home Assistant resources alongside the operator. |
| webhook.certManager.enabled | bool | `false` | Have cert-manager issue the webhook's serving certificate instead of the operator self-managing it. Requires cert-manager to be installed. When false (the default) the operator generates and rotates a self-signed certificate and injects the CA itself, so cert-manager is not a dependency. |
| webhook.enabled | bool | `true` | Run the validating admission webhook, which checks resource coherence at admission time. Enabled by default; setting this to false runs the operator with `ENABLE_WEBHOOKS=false` and renders no webhook resources. |
| webhook.failurePolicy | string | `"Ignore"` | failurePolicy for the ValidatingWebhookConfiguration. `Ignore` (the default) keeps validation best-effort, so resource creation is never blocked while the webhook is unavailable — during an operator rollout, for instance. Use `Fail` to reject invalid resources strictly. |
| webhook.port | int | `9443` | Port the webhook server listens on inside the operator pod. Changing this from the default 9443 requires an operator image supporting `--webhook-port`; with an ingress NetworkPolicy enabled, temporarily allow both old and new ports during a rollout until old endpoints retire. |
