package migration

import (
	"fmt"
	"regexp"
	"strings"

	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
)

// sensitiveObservationPattern catches values that must not leave the trusted
// cluster in a status projection, even when they were copied into a condition
// or preflight reason by an external observer.
var sensitiveObservationPattern = regexp.MustCompile(
	`(?i)(token|secret|password|credential|authorization|api[_-]?key|://|@)`)

// safeObservationText keeps short, human-readable observations and replaces
// anything that looks like a URL, credential or secret value.
func safeObservationText(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if len(value) > 200 || sensitiveObservationPattern.MatchString(value) {
		return "Redacted"
	}
	return value
}

const (
	StatusSchemaVersion    = "migration-status/v1"
	PreflightSchemaVersion = "migration-preflight/v1"
)

// StatusView is the stable non-secret status projection used by the migration
// CLI. It deliberately omits the full custom resource, Secret references and
// raw condition messages.
type StatusView struct {
	SchemaVersion string             `json:"schemaVersion"`
	Name          string             `json:"name"`
	Namespace     string             `json:"namespace"`
	UID           string             `json:"uid,omitempty"`
	Phase         string             `json:"phase,omitempty"`
	Reason        string             `json:"reason,omitempty"`
	NextActions   []StatusNextAction `json:"nextActions,omitempty"`
}

type StatusNextAction struct {
	ID     string `json:"id"`
	Reason string `json:"reason,omitempty"`
}

// PreflightView is a read-only projection of the most recent controller
// preparation observation. A missing observation is Unknown, never Ready.
type PreflightView struct {
	SchemaVersion string             `json:"schemaVersion"`
	Name          string             `json:"name"`
	Namespace     string             `json:"namespace"`
	UID           string             `json:"uid,omitempty"`
	Ready         bool               `json:"ready"`
	Checks        []PreflightCheck   `json:"checks,omitempty"`
	NextActions   []StatusNextAction `json:"nextActions,omitempty"`
}

type PreflightCheck struct {
	ID          string `json:"id"`
	Result      string `json:"result"`
	Reason      string `json:"reason,omitempty"`
	Remediation string `json:"remediation,omitempty"`
}

func StatusForMigration(op *hav1alpha1.HomeAssistantMigration) (*StatusView, error) {
	if op == nil || strings.TrimSpace(op.Name) == "" || strings.TrimSpace(op.Namespace) == "" {
		return nil, fmt.Errorf("migration status requires an operation")
	}
	view := &StatusView{
		SchemaVersion: StatusSchemaVersion,
		Name:          op.Name,
		Namespace:     op.Namespace,
		UID:           string(op.UID),
		Phase:         op.Status.Phase,
	}
	for _, condition := range op.Status.Conditions {
		if condition.Type == "Progressing" && condition.Reason != "" {
			view.Reason = safeObservationText(condition.Reason)
			break
		}
	}
	if op.Status.Execution != nil {
		for _, action := range op.Status.Execution.NextActions {
			view.NextActions = append(view.NextActions, StatusNextAction{
				ID: safeObservationText(action.ID), Reason: safeObservationText(action.Reason),
			})
		}
	}
	return view, nil
}

func PreflightForMigration(op *hav1alpha1.HomeAssistantMigration) (*PreflightView, error) {
	if op == nil || strings.TrimSpace(op.Name) == "" || strings.TrimSpace(op.Namespace) == "" {
		return nil, fmt.Errorf("migration preflight requires an operation")
	}
	view := &PreflightView{
		SchemaVersion: PreflightSchemaVersion,
		Name:          op.Name,
		Namespace:     op.Namespace,
		UID:           string(op.UID),
	}
	if op.Status.Execution == nil || op.Status.Execution.Preflight == nil {
		view.Checks = []PreflightCheck{{
			ID:     "preparation",
			Result: "Unknown",
			Reason: "controller has not published a preflight observation",
		}}
		return view, nil
	}
	view.Ready = op.Status.Execution.Preflight.Ready && op.Status.Execution.ObservedGeneration == op.Generation
	for _, check := range op.Status.Execution.Preflight.Checks {
		view.Checks = append(view.Checks, PreflightCheck{
			ID:          safeObservationText(check.ID),
			Result:      check.Result,
			Reason:      safeObservationText(check.Reason),
			Remediation: safeObservationText(check.Remediation),
		})
	}
	for _, action := range op.Status.Execution.NextActions {
		view.NextActions = append(view.NextActions, StatusNextAction{
			ID: safeObservationText(action.ID), Reason: safeObservationText(action.Reason),
		})
	}
	return view, nil
}
