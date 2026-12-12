# Operator architecture map

This map helps locate code; it is not a feature inventory or a guarantee that every directory exists on every branch. Check the current checkout and its instructions.

## System boundaries

The operator uses the Kubernetes API to observe CRs and manage resources, and communicates with Home Assistant through its API. Home Assistant, the user, the operator, and external controllers may have different ownership scopes. Details depend on the resource and feature; do not assume the operator manages all HA state.

## Where to look

| Path in operator repository | Purpose |
| --- | --- |
| `api/` | Public API types, Kubebuilder validation, and generated deepcopy code. Check the API version used on the current branch. |
| `internal/controller/` | Reconcilers, helpers, status, and controller tests. Identify the responsible Kind, resource owner, and existing watches. |
| `internal/haclient/` | HA communication, including HTTP/WebSocket. Check existing methods, errors, and endpoint semantics. |
| `internal/webhook/` | Admission validation; its presence does not replace schema/CEL or runtime checks. |
| `config/` | Manifests, CRDs, RBAC, manager, and sample resources. |
| `charts/homeassistant-operator/` | Helm distribution; check synchronization and CRD upgrade rules. |
| `test/e2e/` | Scenarios requiring a real cluster, HA, or other controllers. |
| `docs/`, `Makefile`, `.github/workflows/` | Documentation and actual commands and verification for the current branch. |

## Tracing a change

1. Find the API type, its schema, and the Kind's reconciler. Check controller registration, watches, and dependency reads.
2. Follow the change through child resources and HA calls to status, Events, and deletion. Check what is managed and what belongs to the user or another controller.
3. Assess availability and security: Secret/RBAC, namespace, workload, network, optional APIs, and restart behavior.
4. Check generated CRDs, Helm/manifest distribution, and documentation when the public contract or installation changes.

Shared helpers are useful, but do not introduce a common reconciler for different Kinds merely to remove duplication. Solutions should remain lightweight for k3s and ARM64.
