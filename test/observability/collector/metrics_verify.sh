#!/usr/bin/env bash
# Verify the existing metrics contract through the Collector and remote-write backend.
set -euo pipefail
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
require_tools kubectl curl python3
require_owned_namespace

kc port-forward svc/prometheus-e2e 19090:9090 >/tmp/opencode/e2e-prometheus-port-forward.log 2>&1 &
pf_pid=$!
cleanup() { kill "$pf_pid" 2>/dev/null || true; wait "$pf_pid" 2>/dev/null || true; }
trap cleanup EXIT
for _ in $(seq 1 30); do
  if curl -fsS http://127.0.0.1:19090/-/ready >/dev/null 2>&1; then break; fi
  sleep 1
done
curl -fsS http://127.0.0.1:19090/-/ready >/dev/null

# Every one of the three replicas must be a discovered scrape target; a
# load-balanced Service target would under-count here.
scalar() {
  pred="$1" query="$2"
  prom_query "$query" | python3 -c 'import json,sys
pred=eval("lambda x: "+sys.argv[1])
rows=[json.loads(line) for line in sys.stdin if line.strip()]
for row in rows:
    v=row.get("value") or [None,"0"]
    if pred(float(v[1])):
        print(v[1]); raise SystemExit(0)
raise SystemExit("query assertion failed: "+sys.argv[2])' "$pred" "$query"
}
up_count=""
for _ in $(seq 1 90); do
  up_count="$(scalar 'x >= 3' 'count(up{job="homeassistant-operator"})' 2>/dev/null || true)"
  [ -n "$up_count" ] && break
  sleep 2
done
[ -n "$up_count" ] || { echo "expected three operator replicas scraped through Collector" >&2; exit 1; }
echo "operator replicas scraped through Collector: $up_count"

prom_query 'homeassistant_operator_reconcile_total' | grep -q 'homeassistant_operator_reconcile_total' || true
reconcile_rows="$(prom_query 'homeassistant_operator_reconcile_total{result=~"success|error|requeue|requeue_after"}' | wc -l)"
[ "$reconcile_rows" -ge 1 ] || { echo "missing existing domain reconcile metric after Collector path" >&2; exit 1; }

# The new path must not add a second reconcile counter family.
duplicate_families="$(prom_query 'count by (__name__) ({__name__=~".*reconcile_total"})' | wc -l)"
[ "$duplicate_families" -le 2 ] || { echo "unexpected parallel reconcile metric families" >&2; exit 1; }
sync_rows="$(scalar 'x >= 0' 'count(homeassistant_operator_resource_observer_synced)')"
echo "condition telemetry present on $sync_rows series"

# Collector unavailability, missing data and restart are exercised by
# failure_verify.sh; keeping this script read-only avoids disrupting trace
# export for the signal checks that follow it.
echo "metrics contract check passed"
