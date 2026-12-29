# Verify operator images with Kyverno

*Ecosystem guide — enforce the operator image signature at admission time.*

[Kyverno](https://kyverno.io/) is a third-party admission controller that this
project does not ship or control. This guide was tested with Kyverno CLI 1.20;
other versions may need adjustments. The sample uses the stable
`policies.kyverno.io/v1 ImageValidatingPolicy` API available in Kyverno 1.20.

The [sample policy](https://github.com/przemekhys/homeassistant-operator/blob/main/hack/kyverno/verify-homeassistant-operator-image.yaml)
requires matching images to carry a signature from this project's GitHub Actions
release workflow. It checks containers, init containers, and ephemeral containers.
For manual release verification, see [verify signed releases](../how-to/verify-signed-releases.md).

The policy contains:

```yaml
apiVersion: policies.kyverno.io/v1
kind: ImageValidatingPolicy
metadata:
  name: verify-homeassistant-operator-image
  annotations:
    policies.kyverno.io/title: Verify homeassistant-operator image signature
    policies.kyverno.io/category: Software Supply Chain
    policies.kyverno.io/severity: high
    policies.kyverno.io/description: >-
      Requires that any ghcr.io/przemekhys/homeassistant-operator image was signed
      by the project's own GitHub Actions release workflow (keyless Sigstore
      signing), rejecting unsigned or tampered images at admission time.
spec:
  # Start new adoptions with Audit (log-only) before switching to Deny.
  validationActions: [Deny]
  failurePolicy: Fail
  webhookConfiguration:
    timeoutSeconds: 30
  matchConstraints:
    resourceRules:
      - apiGroups: [""]
        apiVersions: ["v1"]
        operations: [CREATE, UPDATE]
        resources: [pods]
      - apiGroups: [""]
        apiVersions: ["v1"]
        operations: [UPDATE]
        resources: [pods/ephemeralcontainers]
  matchImageReferences:
    - glob: "ghcr.io/przemekhys/homeassistant-operator*"
  validationConfigurations:
    mutateDigest: true
    verifyDigest: true
    required: true
  attestors:
    - name: release
      cosign:
        keyless:
          identities:
            - issuer: "https://token.actions.githubusercontent.com"
              subjectRegExp: '^https://github\.com/przemekhys/homeassistant-operator/\.github/workflows/release\.yml@refs/tags/.*$'
        ctlog:
          url: https://rekor.sigstore.dev
  validations:
    - expression: >-
        images.containers.all(image, verifyImageSignatures(image, [attestors.release]) > 0) &&
        images.initContainers.all(image, verifyImageSignatures(image, [attestors.release]) > 0) &&
        images.ephemeralContainers.all(image, verifyImageSignatures(image, [attestors.release]) > 0)
      message: Image must be signed by the project release workflow.
```

## Apply the policy

The following command assumes Kyverno 1.20 is installed and the project checkout
is available locally. Review the policy before applying it to your cluster.

!!! warning "Roll out with Audit first"
    The sample defaults to `validationActions: [Deny]`. For a first adoption in
    an existing cluster, consider switching it to `[Audit]` (log-only) to confirm
    it matches as expected before enforcing rejections.

```bash
kubectl apply -f hack/kyverno/verify-homeassistant-operator-image.yaml
```

Once the policy is enforced, test a signed image and an image matching the
policy's image reference pattern that lacks a valid project signature. Use a
test environment and replace the image references with ones available there:
the signed image should be admitted and the unsigned image rejected.
