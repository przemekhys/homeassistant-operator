# 0012. Versioned and verifiable releases

## Context

The image, chart, and installation manifest distribute the same release. Packaging errors, incompatible versions, or inability to verify provenance can affect many features.

## Decision

Publish versioned, mutually consistent installation artifacts and enable verification of their integrity and provenance. Sign the image, OCI chart, and checksum artifact using a keyless mechanism tied to the workflow identity. Also test the actually published chart, not only local rendering.

## Consequences

- Users can verify what they downloaded and which release process produced the artifact.
- The release pipeline depends on successful signing and publication.
- A post-publication smoke test failure requires a visible alert and maintainer decision; automatic artifact withdrawal is not planned.
