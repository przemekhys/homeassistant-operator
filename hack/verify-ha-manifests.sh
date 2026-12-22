#!/usr/bin/env bash
# verify-ha-manifests.sh — assert that Helm and Kustomize HA profiles render the
# same operator availability constraints, and that single-replica defaults do not.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"
# shellcheck source=hack/lib-helm.sh
source "$ROOT/hack/lib-helm.sh"

YQ="$(hh_yq)"
hh_require helm
rc=0

assert_ha_profile() {
  local f="$1" label="$2"
  local replicas max_surge max_unavail pdb_count pdb_min pdb_api
  local dep_control dep_name anti_key anti_sel_control anti_sel_name
  local pdb_sel_control pdb_sel_name

  replicas="$("$YQ" ea 'select(.kind=="Deployment") | .spec.replicas' "$f")"
  max_surge="$("$YQ" ea 'select(.kind=="Deployment") | .spec.strategy.rollingUpdate.maxSurge' "$f")"
  max_unavail="$("$YQ" ea 'select(.kind=="Deployment") | .spec.strategy.rollingUpdate.maxUnavailable' "$f")"
  [ "$replicas" = "3" ] && [ "$max_surge" = "0" ] && [ "$max_unavail" = "1" ] || {
    echo "❌ ${label}: Deployment must use 3 replicas, maxSurge 0 and maxUnavailable 1 (got ${replicas}/${max_surge}/${max_unavail})" >&2
    return 1
  }
  local ready_path
  ready_path="$("$YQ" ea 'select(.kind=="Deployment") | .spec.template.spec.containers[0].readinessProbe.httpGet.path' "$f")"
  [ "$ready_path" = "/readyz/webhook" ] || {
    echo "❌ ${label}: HA readiness probe path = '${ready_path}', want '/readyz/webhook'" >&2
    return 1
  }
  dep_control="$("$YQ" ea 'select(.kind=="Deployment") | .spec.template.metadata.labels["control-plane"]' "$f")"
  dep_name="$("$YQ" ea 'select(.kind=="Deployment") | .spec.template.metadata.labels["app.kubernetes.io/name"]' "$f")"
  anti_key="$("$YQ" ea 'select(.kind=="Deployment") | .spec.template.spec.affinity.podAntiAffinity.requiredDuringSchedulingIgnoredDuringExecution[] | select(.topologyKey=="kubernetes.io/hostname") | .labelSelector.matchLabels["control-plane"]' "$f" | head -1)"
  anti_sel_control="$("$YQ" ea 'select(.kind=="Deployment") | .spec.template.spec.affinity.podAntiAffinity.requiredDuringSchedulingIgnoredDuringExecution[] | select(.topologyKey=="kubernetes.io/hostname") | .labelSelector.matchLabels["control-plane"]' "$f" | head -1)"
  anti_sel_name="$("$YQ" ea 'select(.kind=="Deployment") | .spec.template.spec.affinity.podAntiAffinity.requiredDuringSchedulingIgnoredDuringExecution[] | select(.topologyKey=="kubernetes.io/hostname") | .labelSelector.matchLabels["app.kubernetes.io/name"]' "$f" | head -1)"
  [ -n "$anti_key" ] && [ "$anti_sel_control" = "$dep_control" ] && [ "$anti_sel_name" = "$dep_name" ] || {
    echo "❌ ${label}: required hostname podAntiAffinity does not select the operator pods" >&2
    return 1
  }
  pdb_count="$("$YQ" ea '[select(.kind=="PodDisruptionBudget")] | length' "$f")"
  pdb_api="$("$YQ" ea 'select(.kind=="PodDisruptionBudget") | .apiVersion' "$f")"
  pdb_min="$("$YQ" ea 'select(.kind=="PodDisruptionBudget") | .spec.minAvailable' "$f")"
  pdb_sel_control="$("$YQ" ea 'select(.kind=="PodDisruptionBudget") | .spec.selector.matchLabels["control-plane"]' "$f")"
  pdb_sel_name="$("$YQ" ea 'select(.kind=="PodDisruptionBudget") | .spec.selector.matchLabels["app.kubernetes.io/name"]' "$f")"
  [ "$pdb_count" = "1" ] && [ "$pdb_api" = "policy/v1" ] && [ "$pdb_min" = "2" ] &&     [ "$pdb_sel_control" = "$dep_control" ] && [ "$pdb_sel_name" = "$dep_name" ] || {
    echo "❌ ${label}: PDB must be policy/v1 minAvailable=2 and select Deployment pods (count=${pdb_count}, api=${pdb_api}, min=${pdb_min})" >&2
    return 1
  }
  echo "✅ ${label}: 3 replicas, bounded rollout, hostname anti-affinity and matching PDB"
}

assert_default_profile() {
  local f="$1" label="$2" pdb_count anti_count
  pdb_count="$("$YQ" ea '[select(.kind=="PodDisruptionBudget")] | length' "$f")"
  anti_count="$("$YQ" ea '[select(.kind=="Deployment") | .spec.template.spec.affinity.podAntiAffinity.requiredDuringSchedulingIgnoredDuringExecution[]? | select(.topologyKey=="kubernetes.io/hostname")] | length' "$f")"
  local ready_path
  ready_path="$("$YQ" ea 'select(.kind=="Deployment") | .spec.template.spec.containers[0].readinessProbe.httpGet.path' "$f")"
  if [ "$pdb_count" != "0" ] || [ "$anti_count" != "0" ] || [ "$ready_path" != "/readyz" ]; then
    echo "❌ ${label}: single-replica default must not render HA constraints or the webhook-specific readiness path" >&2
    return 1
  fi
  echo "✅ ${label}: single-replica default remains free of HA constraints"
}

h_default="$(mktemp)"; h_ha="$(mktemp)"; k_default="$(mktemp)"; k_ha="$(mktemp)"
trap 'rm -f "$h_default" "$h_ha" "$k_default" "$k_ha"' EXIT
hh_render_helm > "$h_default"
hh_render_helm --set highAvailability.enabled=true --set replicaCount=3 > "$h_ha"
hh_render_kustomize config/default > "$k_default"
hh_render_kustomize config/ha > "$k_ha"

assert_default_profile "$h_default" "Helm default" || rc=1
assert_default_profile "$k_default" "Kustomize default" || rc=1
assert_ha_profile "$h_ha" "Helm HA" || rc=1
assert_ha_profile "$k_ha" "Kustomize HA" || rc=1

[ "$rc" -eq 0 ] && echo "✅ Helm and Kustomize HA profiles are consistent"
exit "$rc"
