# 0006. Validation as close to the data as possible

## Context

Invalid data can be rejected in the CRD schema or a webhook, or detected during reconciliation. An inappropriate choice increases dependence on operator availability or the risk of blocking valid resources.

## Decision

Express local deterministic rules in the CRD schema or CEL when sufficient. Use webhooks for fast checks the schema cannot express, and leave external-state-dependent and long-running checks to reconcile. Webhook collision checks are best effort, not a concurrency lock.

## Consequences

- Simple rules work without webhook server availability.
- Webhooks require care around latency and false rejections.
- Admission checks must not be represented as an atomic uniqueness guarantee; specified collision checks allow fail-open.
