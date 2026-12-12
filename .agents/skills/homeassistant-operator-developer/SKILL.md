---
name: homeassistant-operator-developer
description: Develop, change, or review the Home Assistant Kubernetes Operator. Use for its Go controllers, CRDs, Home Assistant API client, reconciliation, security, observability, installation, tests, and architectural decisions. Consult the shared ADRs before architectural changes and verify behaviour in the current checkout.
---

# Home Assistant Operator Developer

Help develop the **Home Assistant Kubernetes Operator**, not configure a general Home Assistant installation. Use this skill to design, implement, and review operator changes.

## Before you begin

1. Identify the operator repository directory and branch; check local instructions and existing changes. This skill may be linked from a separate tools repository: do not assume the current directory contains the operator code.
2. Read the task requirements and trace relevant code, tests, and documentation in the **current checkout**. Resources, API versions, and target names vary by branch; these instructions do not replace checking the implementation.
3. Open the [ADR index](adr/README.md), then the decisions relevant to the task. ADRs are binding architectural decisions, not proof that existing code already complies. Explain conflicts with higher-priority instructions, task scope, or code; do not present them as resolved.
4. Select the necessary materials below. Do not copy all documentation into context unless the task requires it.

## Task materials

Skill and ADR paths are relative to this file; code paths in the materials are relative to the operator checkout. If the skill was copied without its `adr/` directory, report the missing ADRs and do not claim to have checked them.

| Area | Read |
| --- | --- |
| Project map, controllers, CRDs, HA client | [Architecture](references/architecture.md) |
| Reconcile, validation, ownership, secrets, compatibility | [Development patterns](references/development.md) and relevant ADRs |
| Tests, API generation, Helm, quality gates | [Verification](references/verification.md) |
| Metrics, logs, status, alerts, operator diagnostics | [Observability](references/observability.md) |
| User documentation organization | [ADR 0014: Diátaxis](adr/0014-diataxis-documentation.md) |
| Cross-cutting decisions | [ADR index](adr/README.md) |

## Working principles

- Preserve idempotent, level-triggered reconciliation. Distinguish waiting from errors and do not retry an unsafe operation merely because its outcome is unknown.
- Respect data ownership: establish whether the operator manages an object before changing or deleting it. Do not assume adoption authorizes overwriting.
- Do not expose secrets in status, events, or logs. Apply least-privilege RBAC and consider the separate security boundaries of the operator and HA workloads.
- When designing production features, consider diagnostics: operational questions, existing signals, safe labels, and telemetry tests. Successful reconciliation does not prove resource readiness, and missing data does not mean health.
- Preserve existing API compatibility and explicitly identify experimental features. Choose the least costly appropriate validation layer: schema/CEL, webhook, or reconcile.
- Do not assume optional dependencies exist or install them without explicit need and authorization. Do not hide their absence through an implicit fallback.
- Choose tests according to risk; check idempotence, missing dependencies, errors, and restart behavior when relevant. Run required checks or clearly report what could not be run.
- For new controllers, CRDs, and chart changes, follow the applicable [development patterns](references/development.md) and [verification](references/verification.md) guidance.

## Completion

Review the diff, generated artifacts, documentation currency, and tests appropriate to the scope. Summarize changes, checks performed and omitted, and significant discrepancies or risks. Do not claim a test passed without evidence.
