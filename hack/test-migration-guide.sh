#!/usr/bin/env bash
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
guide="${1:-"$root/docs/how-to/migrate-existing-instance.md"}"

for required in \
  "## 1. Scan the source" \
  "## 2. Confirm network reachability and prepare execution input" \
  "## 3. Create the paused migration operation" \
  "## 4. Inspect read-only preflight" \
  "## 5. Approve and observe each execution stage" \
  "## 6. Verify, resume, and manually cut over" \
  "## 7. Review imported resources" \
  "## Cancel safely" \
  "## Unknown outcome and manual return" \
  "ha-operator-migrate status" \
  "ha-operator-migrate verify" \
  "--stage backup --confirm" \
  "--stage backup-settings-stable --confirm" \
  "targetVerificationSecret" \
  "ha-target-verification-token" \
  "--stage source-stop --confirm" \
  "--stage restore --confirm" \
  "--stage resume --confirm" \
  "--stage manual-cutover --confirm" \
  "agents" \
  "backup/config/update" \
  "auth/long_lived_access_token" \
  "migration.execution.cliUsers" \
  "migration.execution.cliGroups" \
  "storageClassName" \
  "HomeAssistantConfiguration" \
  "Re-run \`scan\`" \
  "WaitingForConfiguration" \
  "<...>"; do
  if ! grep -Fq -- "$required" "$guide"; then
    echo "migration guide lacks required instruction: $required" >&2
    exit 1
  fi
done

for file in target.yaml migration-input.yaml cli-rbac.yaml worker-rbac.yaml; do
  if [[ ! -s "$root/config/samples/migration/$file" ]]; then
    echo "missing migration guide input: $file" >&2
    exit 1
  fi
done
