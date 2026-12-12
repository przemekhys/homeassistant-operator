# 0001. Reliable and safe reconciliation

## Context

Controllers manage Kubernetes resources and Home Assistant state. Reconcile can run repeatedly, including after operator restart or temporary dependency unavailability. A response to an external operation may be lost after acceptance, and acceptance alone does not prove success.

## Decision

Controllers read desired and actual state, compare them, and make only necessary changes. Repeated reconciliation without a state change should not cause unnecessary writes. Waiting for a dependency is an operational state reported in status and eligible for retry, not automatically a critical error.

For operations that may be unsafe to repeat, persist the request identity and evidence of its progress. After an ambiguous outcome, observe available state; if it cannot be resolved, report an unknown outcome and require explicit resolution or a new request. Restart or ordinary reconciliation does not authorize a retry.

Status distinguishes waiting, success, failure, and an unknown outcome when it cannot be resolved. Success requires evidence appropriate to the operation, not merely request acceptance or pod readiness.

## Consequences

- Fewer unnecessary writes, restarts, and side effects.
- Implementations must detect differences correctly and recover state after restart.
- Events and subsequent invocations cannot be the sole source of knowledge about durable state.
- Operations with unsafe side effects require durable identifiers and evidence; some failures require administrator intervention.
- Success evidence must be defined and request state distinguished from the actual outcome.
