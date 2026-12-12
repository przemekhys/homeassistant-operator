# Verifying changes

Run commands from the operator checkout, not the skill directory. First check the current `Makefile` and test documentation: targets and their effects may differ between branches. Do not run operations on an existing cluster or destructive cleanup without appropriate scope and authorization.

## Test level

- **Unit**: pure logic, transformations, validation, errors, and comparisons.
- **Integration/envtest**: controller behavior against the Kubernetes API, status, owner references, and watches; use an `httptest` mock at the HA client boundary where sufficient.
- **E2E or chart test**: real HA, networking, external controller, or installation/upgrade behavior that a mock cannot reliably reproduce. Do not add expensive E2E tests solely for upstream Kubernetes behavior when a lower-level test suffices.

As appropriate, check no changes on repeated reconciliation, state changes, retries and errors, missing dependencies or permissions, secret rotation, conflicts, deletion, restart, and unknown outcomes. For public APIs include compatibility and upgrades of existing resources. For backup/restore operations also test the real flow when required by the contract or task; a mock alone does not prove recoverability.

## Generation and checks

The following commands exist in a known checkout, but confirm them in the `Makefile` before use:

```sh
make manifests generate  # after API type/marker changes; modifies artifacts
make fmt vet
make lint
make test
make security-check
make helm-sync           # after CRD/RBAC changes when required; modifies chart
make helm-verify         # chart checks, including consistency and documentation
make docs-api            # when API changes require reference updates
```

Do not manually edit generated deepcopy files. After generators, inspect the diff for unrelated changes; do not discard others' work. `make test` may itself run generators and formatting: check target dependencies before running it.

Run E2E, Helm installation tests, and release gates as appropriate to the change and available environment. Explicitly report resource limitations, missing clusters, unrun tests, or unverified HA compatibility rather than implying full validation.
