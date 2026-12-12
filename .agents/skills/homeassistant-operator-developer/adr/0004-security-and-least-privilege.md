# 0004. Security boundaries and least privilege

## Context

Integrations, bootstrap, backup, and migration use sensitive data. Controllers and integrations can gradually accumulate permissions, and the operator's security requirements differ from those of managed Home Assistant pods.

## Decision

Store credentials in appropriately protected Secrets and pass references rather than values in CRs. Do not expose contents in status, events, logs, metrics, or diagnostics. In dedicated operator-account mode, routine work does not use bootstrap credentials; recovery requires an explicit administrator decision.

Grant only permissions required by the feature and justify expansions. In namespace-restricted installations, do not require cluster-wide permissions when namespace-scoped permissions suffice. The operator's own workloads in its namespace must meet PSS `Restricted`; this guarantee does not automatically cover all Home Assistant pods.

## Consequences

- Exposure is reduced, but proper RBAC and cluster Secret protection remain necessary.
- Diagnostics must remain useful without revealing values.
- Previous backup recovery keys must not be automatically deleted merely because the current key changed.
- New features require RBAC review; auxiliary workloads in the operator namespace must also meet `Restricted`.
- HA access to host devices is a separate, explicit security trade-off.
