# 0014. Diátaxis-aligned user documentation

## Context

Users need different information depending on whether they are learning the operator, performing a specific task, looking up an API detail, or understanding how the system works. Mixing these needs on one page makes the right information harder to find and use.

## Decision

Organize user documentation according to Diátaxis, assigning each page one primary purpose:

- **Tutorial** — guides a beginner through learning with a runnable example.
- **How-to** — helps accomplish a specific task, assuming basic tool familiarity.
- **Reference** — describes facts, fields, and behavior for quick lookup.
- **Explanation** — explains concepts, rationale, and trade-offs.

Link related pages instead of duplicating full descriptions. Developer documentation remains separate from these four user documentation categories. Documentation reorganization should preserve existing public URLs or provide redirects.

## Consequences

- Readers can more easily find information suited to their needs.
- Authors must consciously choose a page's purpose and maintain boundaries between content types.
- Reorganization requires checking links and preserving URLs; it does not justify removing current content.
- [ADR 0011](0011-artifact-consistency.md) describes reference generation and currency checks.
