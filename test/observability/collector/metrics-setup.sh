#!/usr/bin/env bash
# Metrics-only baseline uses the same guarded fixture; set OTEL_E2E_ENABLE_TRACES=false
# in a future run if only metrics are required. The full fixture always keeps
# metrics independent and validates the existing contract through Collector.
set -euo pipefail
exec "$(dirname "${BASH_SOURCE[0]}")/setup.sh" "$@"
