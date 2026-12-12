# 0003. Explicit ownership boundaries and safe adoption

## Context

The operator coexists with user resources, external infrastructure, and objects already present in Home Assistant. Incorrect ownership attribution risks overwriting or deleting data.

## Decision

The operator modifies and deletes only resources for which it has established authorization under the declaration and ownership model. It does not take over external objects by default. Adoption of existing HA state requires unambiguous matching and comparison; adoption alone is not blanket permission for later overwrites.

Destructive or irreversible stages require separate, informed consent tied to the operation and its target. Consent to one stage does not authorize subsequent stages or replace verification of their outcomes.

## Consequences

- User resources are protected from accidental takeover and deletion.
- Explicit identification, conflict, owner reference, and finalizer rules are required.
- Ambiguity or missing evidence stops adoption instead of creating duplicates.
- Operations requiring consent need clear stopping points and descriptions of rollback limitations.
