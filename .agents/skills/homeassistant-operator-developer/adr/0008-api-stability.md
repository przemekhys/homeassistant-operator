# 0008. API stability and experimental feature lifecycle

## Context

API changes affect manifests, data stored by Kubernetes, and upgrades. Features changing networking, containers, or security context carry greater risk than ordinary optional fields.

## Decision

Introduce risky changes as explicit experimental opt-ins using the appropriate API mechanism, such as `spec.alpha` or an experimental CRD. Stable APIs should preserve compatibility with existing declarations. Deprecating or removing a version requires an explicit migration path, including data stored in Kubernetes.

## Consequences

- Users can distinguish experimental from stable contracts.
- API promotion and removal require upgrade tests and documentation, not just code type changes.
- `spec.alpha` is not the only way to mark an experiment: a separate experimental Kind can be a distinct boundary.
