#!/usr/bin/env bash
# Ensure exported logs/spans/attributes do not contain test secrets or raw
# bootstrap credentials. Fixture secret values are fixed test-only markers.
set -euo pipefail
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
require_tools kubectl
require_owned_namespace

combined="$(mktemp)"
trap 'rm -f "$combined"' EXIT
operator_logs > "$combined" || true
sink_logs >> "$combined" || true
for forbidden in \
  'otel-e2e-trace-secret-value' \
  'e2e-password-only-for-test' \
  'Authorization:'; do
  if grep -Fq -- "$forbidden" "$combined"; then
    echo "forbidden secret marker leaked to telemetry/logs: $forbidden" >&2
    exit 1
  fi
done
if grep -Eq 'requestBody|responseBody|recoveryKey|secretValue' "$combined"; then
  echo "sensitive payload field marker leaked to telemetry" >&2
  exit 1
fi
echo "privacy checks passed"
