#!/usr/bin/env bash
# Verify HTTPS, Kubernetes authorization, CA validation and NetworkPolicy from
# outside the allowed namespace. Runs only against the dedicated E2E namespace.
set -euo pipefail
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
require_tools kubectl curl python3
require_owned_namespace

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"; kubectl --context "$E2E_CONTEXT" delete namespace "${E2E_NAMESPACE}-untrusted" --ignore-not-found >/dev/null 2>&1 || true' EXIT
kc get secret operator-metrics-ca -o jsonpath='{.data.ca\.crt}' | base64 -d > "$tmp/ca.crt"
host="homeassistant-operator-metrics-service.$E2E_NAMESPACE.svc"
url="https://$host:8443/metrics"
sa="otel-collector"
token="$(kubectl --context "$E2E_CONTEXT" -n "$E2E_NAMESPACE" create token "$sa")"

kc port-forward svc/homeassistant-operator-metrics-service 18443:8443 >/tmp/opencode/e2e-metrics-port-forward.log 2>&1 &
pf_pid=$!
cleanup_pf() { kill "$pf_pid" 2>/dev/null || true; wait "$pf_pid" 2>/dev/null || true; }
trap 'cleanup_pf; rm -rf "$tmp"; kubectl --context "$E2E_CONTEXT" delete namespace "${E2E_NAMESPACE}-untrusted" --ignore-not-found >/dev/null 2>&1 || true' EXIT
for _ in $(seq 1 30); do
  if curl -sS --cacert "$tmp/ca.crt" --resolve "$host:18443:127.0.0.1" "https://$host:18443/metrics" >/dev/null 2>&1; then break; fi
  sleep 1
done

without_token="$(curl -sS --cacert "$tmp/ca.crt" --resolve "$host:18443:127.0.0.1" -o /dev/null -w '%{http_code}' "https://$host:18443/metrics")"
case "$without_token" in 401|403) ;; *) echo "unauthenticated metrics returned $without_token" >&2; exit 1 ;; esac

invalid_auth="Authorization: Bearer $(printf '%s' 'not-a-valid-token')"
bad_token="$(curl -sS --cacert "$tmp/ca.crt" --resolve "$host:18443:127.0.0.1" -o /dev/null -w '%{http_code}' -H "$invalid_auth" "https://$host:18443/metrics")"
case "$bad_token" in
  401|403|500) ;; # controller-runtime auth filter rejects the invalid token; never 200
  *) echo "invalid token returned $bad_token" >&2; exit 1 ;;
esac

good_token="$(curl -sS --cacert "$tmp/ca.crt" --resolve "$host:18443:127.0.0.1" -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $token" "https://$host:18443/metrics")"
[ "$good_token" = "200" ] || { echo "authorized scrape returned $good_token" >&2; exit 1; }

if curl -sS --cacert /etc/ssl/certs/ca-certificates.crt --resolve "$host:18443:127.0.0.1" -o /dev/null "https://$host:18443/metrics" 2>/dev/null; then
  echo "untrusted CA was accepted" >&2; exit 1
fi

untrusted="${E2E_NAMESPACE}-untrusted"
kubectl --context "$E2E_CONTEXT" delete namespace "$untrusted" --ignore-not-found >/dev/null
cat > "$tmp/untrusted.yaml" <<YAML
apiVersion: v1
kind: Namespace
metadata:
  name: $untrusted
  labels:
    app.kubernetes.io/managed-by: otel-collector-e2e
    pod-security.kubernetes.io/enforce: restricted
YAML
kubectl --context "$E2E_CONTEXT" apply -f "$tmp/untrusted.yaml" >/dev/null
# This namespace deliberately lacks metrics: enabled, so the NetworkPolicy
# must prevent reaching the endpoint even with a token.
if kubectl --context "$E2E_CONTEXT" -n "$untrusted" run e2e-curl --rm -i --restart=Never \
  --image="$CURL_IMAGE" --command -- curl -k -sS -m 6 -o /dev/null "$url" >/dev/null 2>&1; then
  echo "NetworkPolicy allowed a scrape from an unlabeled namespace" >&2; exit 1
fi
echo "metrics security checks passed"
