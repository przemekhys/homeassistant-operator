# Verify signed releases

*How-to — verify the provenance and integrity of release artefacts.*

Every release from **v1.2.0** onwards is signed: the container image, the Helm
chart OCI artifact, and a `checksums.txt` bundle on the GitHub Release. Releases
that include `install.yaml` also record its SHA-256 checksum in that bundle.
Signing is keyless, so verification needs no key from the maintainer.


## Prerequisites

- Bash, `awk`, and `sha256sum`; [`cosign`](https://docs.sigstore.dev/cosign/system_config/installation/)
  and the [GitHub CLI](https://cli.github.com/) (`gh`)
- Registry and GitHub access, and the release tag to verify
- [`crane`](https://github.com/google/go-containerregistry) if also checking
  where registry tags point

Run the commands in the same Bash session in a new, empty directory. Use a
trusted installation of the tools. Stop if any command fails; do not install or
run an artefact that has not passed verification.

## What is signed

| Artifact | What it is |
|---|---|
| Container image | The multi-architecture (amd64/arm64) manifest list pushed to `ghcr.io/przemekhys/homeassistant-operator` |
| Helm chart | The chart packaged and pushed as an OCI artifact to `oci://ghcr.io/przemekhys/charts/homeassistant-operator` |
| `checksums.txt` | A signed text file listing the image and chart digests and checksums for release files, including the migration assets and `kubectl-ha` plugin assets when published |

All three are signed **keyless**, using [Sigstore](https://www.sigstore.dev/)/`cosign`,
bound to this repository's own GitHub Actions release workflow identity. There is
no long-lived signing key anywhere — the maintainer never generates, stores, or
rotates one. Each signature is backed by a short-lived certificate from Sigstore's
Fulcio and a public transparency-log entry in Rekor, which is what the verification
commands below check against.

## A note on version tags

Two different tags name the same release, and mixing them up is the usual reason
a verification command fails:

| What | Tag | Example |
|------|-----|---------|
| Git tag and GitHub Release | with `v` | `v1.4.0` |
| Container image and Helm chart in the registry | **without** `v` | `1.4.0` |

The release pipeline strips the `v` when it publishes to the registry, so
`ghcr.io/przemekhys/homeassistant-operator:v1.4.0` does not exist — only
`:1.4.0` does.

## Verify the signed checksum list

This first step authenticates the list, **not the downloaded files or registry
artefacts**. Complete the relevant sections below before using them. To verify
the whole release, complete all sections through the migration CLI and, for
releases from v1.10.0 onward, also the `kubectl-ha` plugin CLI section.

The example uses the `v1.10.0` release tag; it is illustrative and does not
assert that this release has been published. Replace it with the release you
intend to use. Older releases may not contain the same migration assets or
`kubectl-ha` plugin assets and cannot be verified with these commands unchanged.

```bash
VERSION=v1.10.0
IDENTITY="https://github.com/przemekhys/homeassistant-operator/.github/workflows/release.yml@refs/tags/$VERSION"
ISSUER=https://token.actions.githubusercontent.com

gh release download "$VERSION" \
  --repo przemekhys/homeassistant-operator \
  -p 'install.yaml' -p 'checksums.txt*' -p 'ha-operator-migrate_*' -p 'kubectl-ha_*'

cosign verify-blob \
  --bundle checksums.txt.sigstore.json \
  --certificate-identity "$IDENTITY" \
  --certificate-oidc-issuer "$ISSUER" \
  checksums.txt
```

Expected output: `Verified OK`.

`--repo` makes this work outside a clone. The certificate identity is pinned to
the selected tag and release workflow, not just any tag. If verification fails,
stop: do not trust `checksums.txt` or continue with the following checks.

The verified file names the image and chart digests plus the installation-manifest checksum:

```bash
cat checksums.txt
```
```
sha256:2e0b7dd8...  container-image  ghcr.io/przemekhys/homeassistant-operator
sha256:147bee7a...  helm-chart       oci://ghcr.io/przemekhys/charts/homeassistant-operator
sha256:4e71a9c3...  kustomize-manifest  install.yaml
sha256:...         migration-cli    ha-operator-migrate_1.10.0_linux_amd64
sha256:...         migration-cli    ha-operator-migrate_1.10.0_linux_arm64
sha256:...         migration-guide  ha-operator-migrate_1.10.0_guide.tar.gz
sha256:...         kubectl-ha-cli   kubectl-ha_1.10.0_linux_amd64
sha256:...         kubectl-ha-cli   kubectl-ha_1.10.0_linux_arm64
sha256:...         kubectl-ha-archive  kubectl-ha_1.10.0_linux_amd64.tar.gz
sha256:...         kubectl-ha-archive  kubectl-ha_1.10.0_linux_arm64.tar.gz
```

## Verify the container image

Take the digest from the file you just verified — no separate tooling needed:

```bash
IMAGE=ghcr.io/przemekhys/homeassistant-operator
IMAGE_DIGEST=$(awk -v ref="$IMAGE" '$2=="container-image" && $3==ref {digest=$1; n++} END {if (n!=1 || digest !~ /^sha256:[0-9a-f]+$/ || length(digest)!=71) exit 1; print digest}' checksums.txt) || { echo "Invalid image entry" >&2; return 1 2>/dev/null || exit 1; }

cosign verify \
  --certificate-identity "$IDENTITY" \
  --certificate-oidc-issuer "$ISSUER" \
  "$IMAGE@$IMAGE_DIGEST"
```

To resolve the digest from the tag yourself instead — which also checks that the
tag still points where you expect — use [`crane`](https://github.com/google/go-containerregistry):

```bash
test "$(crane digest "$IMAGE:${VERSION#v}")" = "$IMAGE_DIGEST" && echo "Image tag matches"
```

## Verify the Helm chart

```bash
CHART=ghcr.io/przemekhys/charts/homeassistant-operator
CHART_DIGEST=$(awk -v ref="oci://$CHART" '$2=="helm-chart" && $3==ref {digest=$1; n++} END {if (n!=1 || digest !~ /^sha256:[0-9a-f]+$/ || length(digest)!=71) exit 1; print digest}' checksums.txt) || { echo "Invalid chart entry" >&2; return 1 2>/dev/null || exit 1; }

cosign verify \
  --certificate-identity "$IDENTITY" \
  --certificate-oidc-issuer "$ISSUER" \
  "$CHART@$CHART_DIGEST"
```

Note that the reference passed to `cosign` has no `oci://` prefix, even though
`helm` wants one when installing the same artifact.

This check needs no cluster and no Kyverno — anywhere `cosign` can reach the
registry will do, which makes it a natural preflight step in a GitOps pipeline
before `helm install`/`upgrade` ever runs.

To check the chart tag against the signed digest as well:

```bash
test "$(crane digest "$CHART:${VERSION#v}")" = "$CHART_DIGEST" && echo "Chart tag matches"
```

For either tag comparison, no output and a non-zero exit status means the
digests did not match or the registry lookup failed. Use the verified digest
when deploying; a tag may move after the check.

## Verify the installation manifest

After verifying `checksums.txt`, validate the downloaded `install.yaml` against
its signed checksum before applying it:

```bash
MANIFEST_SHA=$(awk '$2=="kustomize-manifest" && $3=="install.yaml" {digest=$1; n++} END {if (n!=1 || digest !~ /^sha256:[0-9a-f]+$/ || length(digest)!=71) exit 1; print substr(digest, 8)}' checksums.txt) || { echo "Invalid manifest entry" >&2; return 1 2>/dev/null || exit 1; }
printf '%s  install.yaml\n' "$MANIFEST_SHA" | sha256sum -c -
```

Expected output: `install.yaml: OK`. The manifest belongs to the GitHub Release,
so use its release URL rather than a raw source-file URL when installing or
removing the operator.

## Verify the migration CLI

After verifying `checksums.txt`, select the Linux architecture of the machine
that will run the CLI (`amd64` or `arm64`). The download above includes both
binaries and the guide; this example verifies only the selected binary and the
guide. Replace `amd64` when needed.

```bash
ARCH=amd64
CLI="ha-operator-migrate_${VERSION#v}_linux_${ARCH}"
GUIDE="ha-operator-migrate_${VERSION#v}_guide.tar.gz"
verify_release_file() {
  local type=$1 file=$2 sha
  sha=$(awk -v type="$type" -v file="$file" '$2==type && $3==file {digest=$1; n++} END {if (n!=1 || digest !~ /^sha256:[0-9a-f]+$/ || length(digest)!=71) exit 1; print substr(digest, 8)}' checksums.txt) || {
    echo "Invalid checksum entry for $file" >&2
    return 1
  }
  printf '%s  %s\n' "$sha" "$file" | sha256sum -c -
}
verify_release_file migration-cli "$CLI" &&
  verify_release_file migration-guide "$GUIDE"
```

Both checks must print `OK`. If either fails, stop; do not execute the CLI or
extract the guide. On a matching Linux architecture, after both pass:

```bash
chmod +x "./$CLI"
"./$CLI" version --output json
```

Compare the reported version with the selected release and consult the
[compatibility reference](../reference/compatibility.md) before migrating.
To verify the other architecture as well, repeat the checksum step with
`ARCH=arm64` (or `amd64` if you first chose `arm64`). This is necessary for
full verification of all three migration files.

## Verify the kubectl-ha plugin CLI

Starting with v1.10.0, `kubectl-ha` is published as raw Linux binaries and
per-platform archives containing `kubectl-ha` and the installation guide.
Earlier releases do not include these assets. Verify both artifact types
against the signed `checksums.txt` before running or extracting them:

Select the Linux architecture of the machine that will run the plugin (`amd64`
or `arm64`); the selected binary must match that platform. This example
determines the host architecture again, even if the migration section verified
the alternate architecture:

```bash
[ "$(uname -s)" = "Linux" ] || { echo "Linux host required" >&2; exit 1; }
case "$(uname -m)" in
  x86_64|amd64) ARCH=amd64 ;;
  aarch64|arm64) ARCH=arm64 ;;
  *) echo "Unsupported host architecture: $(uname -m)" >&2; exit 1 ;;
esac
KUBECTL_HA_CLI="kubectl-ha_${VERSION#v}_linux_${ARCH}"
validate_kubectl_ha_checksums() {
  local version="${VERSION#v}" arch file count
  for arch in amd64 arm64; do
    file="kubectl-ha_${version}_linux_${arch}"
    count=$(awk -v type="kubectl-ha-cli" -v file="$file" '$2==type && $3==file {n++} END {print n+0}' checksums.txt)
    [ "$count" -eq 1 ] || { echo "Expected exactly one kubectl-ha-cli entry for $file" >&2; return 1; }
    file="${file}.tar.gz"
    count=$(awk -v type="kubectl-ha-archive" -v file="$file" '$2==type && $3==file {n++} END {print n+0}' checksums.txt)
    [ "$count" -eq 1 ] || { echo "Expected exactly one kubectl-ha-archive entry for $file" >&2; return 1; }
  done
  count=$(awk '$2=="kubectl-ha-cli" || $2=="kubectl-ha-archive" {n++} END {print n+0}' checksums.txt)
  [ "$count" -eq 4 ] || { echo "Unexpected kubectl-ha checksum entries" >&2; return 1; }
}
validate_kubectl_ha_checksums &&
  awk '$2=="kubectl-ha-cli" || $2=="kubectl-ha-archive" {print substr($1, 8) "  " $3}' checksums.txt \
    | sha256sum -c - &&
  chmod +x "./$KUBECTL_HA_CLI" &&
  "./$KUBECTL_HA_CLI" --help >/dev/null
```

If checksum verification fails, stop; do not extract or run any `kubectl-ha`
binary or archive.

Install the extracted/binary as `kubectl-ha` on your `PATH`; kubectl then also
discovers it as `kubectl ha`. Both Linux `amd64` and `arm64` binaries and
archives must appear in the manifest; a missing or duplicated entry means the
release is incomplete and must not be used. See the
[kubectl-ha guide](use-ha-cli.md) for usage and limitations.

!!! tip "All of the above in one command"
    [`hack/verify-signatures.sh`](https://github.com/przemekhys/homeassistant-operator/blob/main/hack/verify-signatures.sh)
    in a trusted checkout verifies registry-tag image and chart signatures,
    the signed checksum bundle, the installation manifest, all migration
    files and `kubectl-ha` plugin assets:
    `hack/verify-signatures.sh v1.10.0`. It needs `cosign`, `gh`, `crane`, `awk`
    and `sha256sum` on your PATH. Unlike the digest comparisons above, it does
    not compare the resolved registry tag digests with those in `checksums.txt`.
    Its identity pattern accepts any release tag.

## Verify with Kyverno

To enforce image signature verification at admission time, see the
[Kyverno ecosystem guide](../ecosystem/kyverno.md).
