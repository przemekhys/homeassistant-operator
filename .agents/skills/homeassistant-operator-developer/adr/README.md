# Architecture decision records

ADRs define binding architectural decisions for the project. Their presence does not mean every existing implementation already complies; identify and report discrepancies.

| ADR | Long-term decision |
| --- | --- |
| [0001](0001-reliable-safe-reconciliation.md) | Reliable and safe reconciliation |
| [0003](0003-ownership-and-adoption.md) | Explicit ownership boundaries and safe adoption |
| [0004](0004-security-and-least-privilege.md) | Security boundaries and least privilege |
| [0006](0006-validation-layers.md) | Validation as close to the data as possible |
| [0007](0007-optional-integrations.md) | Optional integrations do not block the operator |
| [0008](0008-api-stability.md) | API stability and experimental feature lifecycle |
| [0011](0011-artifact-consistency.md) | Definition sources and installation artifact consistency |
| [0012](0012-verifiable-releases.md) | Versioned and verifiable releases |
| [0014](0014-diataxis-documentation.md) | Diátaxis-aligned user documentation |

## Consolidation

- Former ADRs 0002 and 0009 were merged into 0001: ambiguous operations and reliable status are elements of safe reconciliation.
- The general principle of separate consent from former ADR 0010 was incorporated into 0003.
- Former ADR 0005 was merged into 0004: secret protection, least privilege, and workload isolation define a shared security boundary.
- Reference generation from former ADR 0013 was incorporated into 0011. Documentation reorganization and migration to a specific engine have no separate ADR.
- Remaining record numbers were preserved, leaving gaps.
