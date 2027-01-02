#!/usr/bin/env bash
# Run all isolated Collector/operator observability checks in dependency order.
set -euo pipefail
DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
source "$DIR/lib.sh"
require_tools kubectl curl python3
require_owned_namespace

"$DIR/config_test.sh"
"$DIR/metrics_verify.sh"
"$DIR/metrics_security_verify.sh"
"$DIR/signals_verify.sh"
"$DIR/failure_verify.sh"
"$DIR/privacy_verify.sh"
echo "all Collector telemetry checks passed"
