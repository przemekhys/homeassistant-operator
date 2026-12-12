# 0007. Optional integrations do not block the operator

## Context

Features may depend on user-provided components such as cert-manager, Gateway API, or HA backup agents. Not every cluster has them.

## Decision

The operator does not install or take over the lifecycle of external components merely because it can integrate with them. A missing optional dependency is visible to the feature that needs it but does not block unrelated features. Do not silently substitute another provider or class for one explicitly selected but unavailable.

## Consequences

- Lightweight installations without the entire dependency ecosystem remain possible.
- Controllers must handle dependencies being absent and appearing later.
- Degradation must be visible and must not be presented as success of the requested feature.
