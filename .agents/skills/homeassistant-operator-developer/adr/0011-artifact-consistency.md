# 0011. Definition sources and installation artifact consistency

## Context

The operator is distributed through Helm and Kubernetes manifests. CRDs, RBAC, security contexts, and documentation can drift between installation paths and generated copies.

## Decision

Source definitions and generated artifacts must have an explicit source of truth and automated consistency checks. `config/` is the source for synchronized Helm artifacts such as CRDs and RBAC. CRD upgrade is an explicit part of the procedure; do not assume `helm upgrade` alone upgrades CRDs.

API references are generated from their definition sources. For Helm values, `charts/homeassistant-operator/values.yaml` is the source of truth; the chart README is the generated reference. CI checks the generated documentation for drift.

## Consequences

- API or permission changes require regeneration and verification of distributed surfaces.
- Tests cover fresh installation and upgrades, including RBAC.
- Users have an additional but documented CRD upgrade step.
