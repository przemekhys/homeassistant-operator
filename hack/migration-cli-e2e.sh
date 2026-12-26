#!/usr/bin/env bash
set -euo pipefail

# Runs the opt-in packaged migration CLI E2E gate on a fresh k3d cluster. It
# never uses the caller's active kubeconfig and removes only its own cluster.
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cluster="${MIGRATION_CLI_E2E_CLUSTER:-ha-migration-cli-e2e}"
k3s_version="${K3S_VERSION:-v1.37.2-k3s1}"
ha_version="${HA_VERSION:-2026.11.0}"
workdir="$(mktemp -d "${TMPDIR:-/tmp}/ha-migration-cli-e2e.XXXXXX")"
kubeconfig="$workdir/kubeconfig"
cluster_created=false

cleanup() {
  if [[ "$cluster_created" == "true" ]]; then
    k3d cluster delete "$cluster" >/dev/null 2>&1 || true
  fi
  rm -rf "$workdir"
}
trap cleanup EXIT INT TERM

command -v k3d >/dev/null || { echo "k3d is required" >&2; exit 1; }
command -v kubectl >/dev/null || { echo "kubectl is required" >&2; exit 1; }
command -v openssl >/dev/null || { echo "openssl is required" >&2; exit 1; }

[[ "$(uname -s)" == "Linux" ]] || { echo "migration CLI E2E requires Linux" >&2; exit 1; }
case "$(uname -m)" in
  x86_64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  *) echo "unsupported migration CLI E2E architecture: $(uname -m)" >&2; exit 1 ;;
esac
dist="${DIST_DIR:-"$root/dist"}"
[[ "$dist" = /* ]] || dist="$PWD/$dist"
version="${VERSION:-$(sed -n 's/^VERSION[[:space:]]*?=[[:space:]]*//p' "$root/Makefile" | head -n1)}"
[[ -n "$version" ]] || { echo "could not determine packaged CLI version" >&2; exit 1; }
VERSION="$version" DIST_DIR="$dist" "$root/hack/package-migrate.sh"
binary="$dist/ha-operator-migrate_${version}_linux_${arch}"
[[ -x "$binary" ]] || { echo "missing packaged CLI: $binary" >&2; exit 1; }

if k3d cluster list -o json | grep -Fq "\"$cluster\""; then
  echo "refusing to replace existing k3d cluster: $cluster" >&2
  exit 1
fi
k3d cluster create "$cluster" --image "rancher/k3s:$k3s_version" --agents 0 \
  --port "8123:30081@loadbalancer" \
  --kubeconfig-update-default=false --kubeconfig-switch-context=false
cluster_created=true
k3d kubeconfig get "$cluster" >"$kubeconfig"
sed -i 's#https://0\.0\.0\.0:#https://127.0.0.1:#g' "$kubeconfig"
export KUBECONFIG="$kubeconfig"

image="${IMG:-homeassistant-operator:migration-cli-e2e}"
make -C "$root" docker-build IMG="$image" >/dev/null
source_host="$(docker network inspect "k3d-${cluster}" --format '{{(index .IPAM.Config 0).Gateway}}')"
[[ -n "$source_host" ]] || { echo "source gateway unavailable" >&2; exit 1; }
umask 077
openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj "/CN=migration-cli-e2e CA" \
  -keyout "$workdir/ca.key" -out "$workdir/ca.crt" >/dev/null 2>&1
openssl req -new -newkey rsa:2048 -nodes -subj "/CN=migration-cli-e2e source" \
  -keyout "$workdir/tls.key" -out "$workdir/tls.csr" >/dev/null 2>&1
printf 'subjectAltName=IP:%s\nextendedKeyUsage=serverAuth\n' "$source_host" >"$workdir/tls.ext"
openssl x509 -req -in "$workdir/tls.csr" -CA "$workdir/ca.crt" -CAkey "$workdir/ca.key" \
  -CAcreateserial -days 2 -extfile "$workdir/tls.ext" -out "$workdir/tls.crt" >/dev/null 2>&1
openssl verify -CAfile "$workdir/ca.crt" -verify_ip "$source_host" "$workdir/tls.crt"
# Both manager and generated workers use this fixture-only image. The test CA
# is public; neither the CA signing key nor the server key is copied into it.
trusted_image="homeassistant-operator:migration-cli-e2e-ca-$$"
mkdir "$workdir/image"
install -m 0644 "$workdir/ca.crt" "$workdir/image/ca.crt"
cat >"$workdir/image/Dockerfile" <<EOF
FROM ${image}
COPY ca.crt /etc/ssl/certs/migration-cli-e2e-ca.pem
EOF
docker build -t "$trusted_image" "$workdir/image" >/dev/null
export IMG="$trusted_image"
export SSL_CERT_FILE="$workdir/ca.crt"
k3d image import "$trusted_image" -c "$cluster"
ha_image="ghcr.io/home-assistant/home-assistant:${ha_version}"
docker image inspect "$ha_image" >/dev/null 2>&1 || docker pull "$ha_image"
ha_archive="$workdir/home-assistant-image.tar"
docker save --output "$ha_archive" "$ha_image"
node="k3d-${cluster}-server-0"
docker cp "$ha_archive" "${node}:/tmp/home-assistant-image.tar"
if ! docker exec "$node" ctr -n k8s.io images import /tmp/home-assistant-image.tar; then
  echo "failed to import Home Assistant image into disposable cluster node" >&2
  exit 1
fi
ha_imported_image="$(docker exec "$node" ctr -n k8s.io images ls -q | grep -F "$ha_image" | head -n1 || true)"
if [[ -z "$ha_imported_image" ]]; then
  echo "could not determine imported Home Assistant image reference" >&2
  docker exec "$node" ctr -n k8s.io images ls >&2
  exit 1
fi
docker exec "$node" ctr -n k8s.io images tag "$ha_imported_image" "$ha_image"

fixture="${MIGRATION_CLI_E2E_FIXTURE:-"$root/hack/migration-cli-e2e-fixture.sh"}"
if [[ ! -x "$fixture" ]]; then
  echo "migration CLI E2E fixture is not executable: $fixture" >&2
  exit 1
fi
fixture_env="$workdir/fixture.env"
HA_MIGRATION_CLI_FIXTURE_ENV="$fixture_env" \
HA_MIGRATION_CLI_FIXTURE_DIR="$workdir" \
HA_MIGRATION_CLI_SOURCE_HOST="$source_host" \
"$fixture" "$kubeconfig" "$ha_version"
# shellcheck disable=SC1090
source "$fixture_env"
curl --silent --show-error --cacert "$workdir/ca.crt" --output /dev/null \
  "${HA_MIGRATION_CLI_SOURCE_URL:?fixture must export source URL}/api/"

# Exercise the same narrowly scoped identity expected by the admission webhook;
# the cluster administrator kubeconfig is used only to prepare the fixture.
cli_kubeconfig="$workdir/cli-kubeconfig"
cp "$kubeconfig" "$cli_kubeconfig"
cli_token="$(kubectl -n "${HA_MIGRATION_CLI_NAMESPACE:?fixture must export namespace}" create token migration-cli --duration=30m)"
kubectl --kubeconfig "$cli_kubeconfig" config set-credentials migration-cli --token="$cli_token" >/dev/null
cli_context="$(kubectl --kubeconfig "$cli_kubeconfig" config current-context)"
kubectl --kubeconfig "$cli_kubeconfig" config set-context "$cli_context" --user=migration-cli >/dev/null
unset cli_token

owner_kubeconfig="$workdir/source-owner-kubeconfig"
cp "$kubeconfig" "$owner_kubeconfig"
owner_token="$(kubectl -n "$HA_MIGRATION_CLI_NAMESPACE" create token migration-source-owner --duration=30m)"
kubectl --kubeconfig "$owner_kubeconfig" config set-credentials migration-source-owner --token="$owner_token" >/dev/null
kubectl --kubeconfig "$owner_kubeconfig" config set-context "$cli_context" --user=migration-source-owner >/dev/null
unset owner_token

if ! HA_MIGRATION_CLI_E2E=true \
HA_MIGRATION_CLI_BINARY="$binary" \
HA_MIGRATION_CLI_NAMESPACE="${HA_MIGRATION_CLI_NAMESPACE:?fixture must export namespace}" \
HA_MIGRATION_CLI_NAME="${HA_MIGRATION_CLI_NAME:?fixture must export migration name}" \
HA_MIGRATION_CLI_SOURCE_OWNER_KUBECONFIG="$owner_kubeconfig" \
HA_MIGRATION_CLI_ADMIN_KUBECONFIG="$kubeconfig" \
KUBECONFIG="$cli_kubeconfig" \
go test "$root/test/e2e" -run TestMigrationCLIOnCluster -count=1 -timeout=25m; then
  echo "Migration fixture diagnostics (no Secret contents):" >&2
  kubectl --kubeconfig "$kubeconfig" -n "$HA_MIGRATION_CLI_NAMESPACE" get pods,jobs,pvc,events >&2 || true
  kubectl --kubeconfig "$kubeconfig" -n "$HA_MIGRATION_CLI_NAMESPACE" logs -l ha.homeassistant.io/migration-worker --all-containers --prefix --tail=80 >&2 || true
  kubectl --kubeconfig "$kubeconfig" -n "$HA_MIGRATION_CLI_NAMESPACE" logs deployment/migration-source -c home-assistant --tail=100 >&2 || true
  # Report structure only: never print HA configuration or archive contents.
  kubectl --kubeconfig "$kubeconfig" -n "$HA_MIGRATION_CLI_NAMESPACE" exec deployment/migration-source -c home-assistant -- \
    python -c 'import glob,json,tarfile; files=glob.glob("/config/backups/*.tar"); print("source archive count:",len(files)); [(lambda t: print("archive members:",[(m.name,m.size,m.type,sorted(m.pax_headers)) for m in t.getmembers()],"metadata shape:",[(lambda x: {k:(sorted(v) if isinstance(v,dict) else v if k in ("version","type","compressed","protected") else type(v).__name__) for k,v in x.items()})(json.load(t.extractfile(m))) for m in t.getmembers() if m.name.lstrip("./")=="backup.json"]))(tarfile.open(p)) for p in files]' >&2 || true
  if [[ "${MIGRATION_CLI_CAPTURE_ARCHIVE:-false}" == "true" ]]; then
    captured="$(mktemp /tmp/opencode/migration-fixture-archive.XXXXXX)"
    if kubectl --kubeconfig "$kubeconfig" -n "$HA_MIGRATION_CLI_NAMESPACE" exec deployment/migration-source -c home-assistant -- \
      python -c 'import glob,sys; p=glob.glob("/config/backups/*.tar"); assert len(p)==1; sys.stdout.buffer.write(open(p[0],"rb").read())' >"$captured"; then
      echo "Disposable fixture archive saved to $captured" >&2
    fi
  fi
  kubectl --kubeconfig "$kubeconfig" -n "$HA_MIGRATION_CLI_NAMESPACE" describe "homeassistantmigration/$HA_MIGRATION_CLI_NAME" >&2 || true
  kubectl --kubeconfig "$kubeconfig" -n homeassistant-operator-system logs deployment/ha-operator-homeassistant-operator --tail=150 >&2 || true
  exit 1
fi
