package migration

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
)

// DiagnosticsSchemaVersion identifies the allowlisted support report.
const DiagnosticsSchemaVersion = migrationprotocol.DiagnosticsViewSchemaVersion

// diagnosticsReasonPattern keeps the report to short protocol codes. Any
// condition text that does not match is replaced with "Redacted" instead of
// being copied into a report that may leave the cluster.
var diagnosticsReasonPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9._-]{0,63}$`)

// DiagnosticsForMigration builds the pseudonymized migration-diagnostics/v1
// report. The pseudonym key is generated locally for this report and is never
// serialized, so a report cannot be mapped back without the caller's process.
func DiagnosticsForMigration(op *hav1alpha1.HomeAssistantMigration) (*migrationprotocol.DiagnosticsView, error) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("create diagnostics pseudonym key: %w", err)
	}
	return diagnosticsForMigration(op, key, time.Now().UTC())
}

// diagnosticsForMigration is deterministic for tests that supply their own key.
func diagnosticsForMigration(
	op *hav1alpha1.HomeAssistantMigration,
	key []byte,
	now time.Time,
) (*migrationprotocol.DiagnosticsView, error) {
	if op == nil || strings.TrimSpace(op.Name) == "" || strings.TrimSpace(op.Namespace) == "" {
		return nil, fmt.Errorf("migration diagnostics requires an operation")
	}
	view := &migrationprotocol.DiagnosticsView{
		ViewMeta: migrationprotocol.ViewMeta{
			SchemaVersion: DiagnosticsSchemaVersion,
			ObservedAt:    now,
		},
		Operation: pseudonym(key, string(op.UID)),
		Target:    pseudonym(key, string(op.UID)+"/"+op.Spec.Target.Name+"/"+op.Spec.Target.UID),
		Phase:     diagnosticsCode(op.Status.Phase, "Unknown"),
	}
	for _, condition := range op.Status.Conditions {
		if condition.Type == "Progressing" && condition.Reason != "" {
			view.Reason = diagnosticsCode(condition.Reason, "Redacted")
			break
		}
	}
	if op.Status.Execution != nil && op.Status.Execution.Preflight != nil {
		for _, check := range op.Status.Execution.Preflight.Checks {
			view.Checks = append(view.Checks, migrationprotocol.ViewCheck{
				ID:     diagnosticsCode(check.ID, "check"),
				Result: diagnosticsCheckResult(check.Result),
			})
		}
	}
	if verification := op.Status.Execution; verification != nil && verification.Verification != nil {
		result := migrationprotocol.CheckUnknown
		if verification.Verification.AccessVerified && migrationprotocol.ValidDigest(verification.Verification.ResultDigest) {
			result = migrationprotocol.CheckPass
		}
		view.Checks = append(view.Checks, migrationprotocol.ViewCheck{
			ID:     "restore-verification",
			Result: result,
		})
	}
	view.Stages = diagnosticsStages(op, key)
	if err := migrationprotocol.ValidateDiagnosticsView(*view); err != nil {
		return nil, err
	}
	return view, nil
}

// ValidateDiagnosticsJSON rejects any report containing fields outside the
// migration-diagnostics/v1 allowlist before it is treated as valid output.
func ValidateDiagnosticsJSON(raw []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var view migrationprotocol.DiagnosticsView
	if err := decoder.Decode(&view); err != nil {
		return fmt.Errorf("decode diagnostics: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return fmt.Errorf("decode diagnostics: trailing document")
	}
	return migrationprotocol.ValidateDiagnosticsView(view)
}

func diagnosticsStages(
	op *hav1alpha1.HomeAssistantMigration,
	key []byte,
) []migrationprotocol.DiagnosticsStage {
	stages := make([]migrationprotocol.DiagnosticsStage, 0, len(op.Spec.ExecutionRequests))
	for _, request := range op.Spec.ExecutionRequests {
		if !isMigrationStage(request.Stage) {
			continue
		}
		stage := migrationprotocol.DiagnosticsStage{
			Stage:   request.Stage,
			Request: pseudonym(key, request.Stage+"/"+request.RequestID),
		}
		for _, attempt := range op.Spec.ExecutionAttempts {
			if attempt.Stage == request.Stage && attempt.RequestID == request.RequestID {
				stage.Attempted = true
				break
			}
		}
		for _, dispatch := range op.Spec.ExecutionDispatches {
			if dispatch.Stage == request.Stage && dispatch.RequestID == request.RequestID {
				stage.Dispatched = true
				break
			}
		}
		for _, resolution := range op.Spec.Resolutions {
			if resolution.Stage == request.Stage && resolution.RequestID == request.RequestID {
				stage.Resolution = resolution.Decision
				break
			}
		}
		stages = append(stages, stage)
	}
	return stages
}

func diagnosticsCheckResult(result string) migrationprotocol.CheckResult {
	switch migrationprotocol.CheckResult(result) {
	case migrationprotocol.CheckPass:
		return migrationprotocol.CheckPass
	case migrationprotocol.CheckFail:
		return migrationprotocol.CheckFail
	default:
		return migrationprotocol.CheckUnknown
	}
}

// diagnosticsCode keeps only allowlisted short codes; everything else becomes
// the supplied fallback. This is the redaction boundary for status reasons.
func diagnosticsCode(value, fallback string) string {
	value = strings.TrimSpace(value)
	if value == "" || !diagnosticsReasonPattern.MatchString(value) {
		return fallback
	}
	return value
}

func pseudonym(key []byte, value string) string {
	if strings.TrimSpace(value) == "" {
		return ""
	}
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(value))
	return "id-" + hex.EncodeToString(mac.Sum(nil))[:12]
}

func isMigrationStage(stage string) bool {
	switch stage {
	case "backup", "upload", "restore":
		return true
	default:
		return false
	}
}
