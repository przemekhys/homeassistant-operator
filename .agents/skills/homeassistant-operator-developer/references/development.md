# Development patterns

Start with relevant ADRs via the [index](../adr/README.md). These are binding architectural decisions; also check project instructions and the actual implementation on the branch. Do not automatically transfer one controller's details to another.

## Reconciliation and state

- Observe actual state, compare it with intent, and write only real changes. Repeated calls without changed inputs should not cause side effects.
- Represent temporary dependency unavailability as waiting with an appropriate requeue; handle actual failures according to the existing controller contract.
- Do not rely solely on process memory or event order for correctness. Identify a durable source of information needed after restart.
- Before retrying an HA mutation, determine whether it is idempotent. When the request outcome is ambiguous, do not assume it was not performed; require available evidence or explicit resolution.
- Status is an observable contract, not unverified proof of success. Conditions should provide a reason and useful information without secrets.

The project constitution requires reconstructible status, while some operational designs require durable receipts. Do not resolve the tension by storing the only evidence in status: check recovery after its loss and report a conflict if the requirements cannot be met.

## Ownership and external effects

- Check owner references, finalizers, HA identifiers, conflicts, deletion, and behavior when dependencies are absent. Do not delete or take over user data without an appropriate contract.
- Separate consent, execution, and verification for risky operations. Missing evidence does not mean success; do not use automatic retry to resolve an unknown outcome.
- Integrate through the existing HA client, accounting for versions, timeouts, and errors. Do not assume a mock proves actual HA behavior.

## API, validation, and security

- Before adding a field or Kind, check existing manifest compatibility, defaults, upgrade, alpha lifecycle, and the responsible controller's scope. Do not introduce a new CRD or sidecar without justifying its cost.
- Use CRD schema/CEL for local deterministic rules; consider a webhook for fast, safe checks the schema cannot express. Validate external state and long-running operations in reconcile. Fail-open webhooks and cached reads do not guarantee atomic uniqueness.
- Store and reference secrets according to the feature contract; never write their values to logs, statuses, or Events. Account for rotation, denied access, namespace, and ownership conflicts.
- Check RBAC, PSS, network, and optional dependency changes in both code and installation paths. Do not assume operator PSS requirements automatically apply to HA workloads.
- Write code comments in English. Content in the public repository must be self-contained; do not reference private planning artifacts or their identifiers.

## Controllers, CRDs, and Helm

- For a new controller, define observed resources, ownership, watches, finalizers, permission boundaries, readiness conditions, and restart behavior. Handle update conflicts and repeated reconciliation without unintended side effects.
- For CRDs, check schema, defaults, versioning, compatibility, and migration; generate required artifacts and verify installation and upgrade compatibility.
- For charts, check defaults, optional component rendering, RBAC, security context, networking, secrets, and compatibility with existing installations. Do not assume optional CRDs exist or enable excessive permissions.
