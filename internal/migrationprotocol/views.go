package migrationprotocol

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

const (
	PreflightViewSchemaVersion    = "migration-preflight/v1"
	StatusViewSchemaVersion       = "migration-status/v1"
	ApprovalViewSchemaVersion     = "migration-approval-preview/v1"
	VerificationViewSchemaVersion = "migration-verification/v1"
	DiagnosticsViewSchemaVersion  = "migration-diagnostics/v1"
)

type CheckResult string

const (
	CheckPass    CheckResult = "Pass"
	CheckFail    CheckResult = "Fail"
	CheckUnknown CheckResult = "Unknown"
)

type ViewCheck struct {
	ID     string      `json:"id"`
	Result CheckResult `json:"result"`
	Reason string      `json:"reason,omitempty"`
}

type ViewMeta struct {
	SchemaVersion string    `json:"schemaVersion"`
	ObservedAt    time.Time `json:"observedAt"`
	OperationUID  string    `json:"operationUID,omitempty"`
	TargetUID     string    `json:"targetUID,omitempty"`
	ReportID      string    `json:"reportID,omitempty"`
}

type NextAction struct {
	ID     string `json:"id"`
	Reason string `json:"reason,omitempty"`
}

type PreflightView struct {
	ViewMeta
	Ready       bool         `json:"ready"`
	Checks      []ViewCheck  `json:"checks"`
	NextActions []NextAction `json:"nextActions,omitempty"`
}

type StatusView struct {
	ViewMeta
	Phase       string       `json:"phase"`
	Reason      string       `json:"reason,omitempty"`
	NextActions []NextAction `json:"nextActions,omitempty"`
}

type ApprovalPreviewView struct {
	ViewMeta
	ApprovalID string `json:"approvalID"`
	ReviewID   string `json:"reviewID"`
}

type VerificationView struct {
	ViewMeta
	AccessVerified bool        `json:"accessVerified"`
	Checks         []ViewCheck `json:"checks"`
	ResultDigest   string      `json:"resultDigest,omitempty"`
}

// DiagnosticsStage is a pseudonymized observation of one execution stage.
// It intentionally omits request IDs, digests and secret references.
type DiagnosticsStage struct {
	Stage      string `json:"stage"`
	Request    string `json:"request,omitempty"`
	Attempted  bool   `json:"attempted"`
	Dispatched bool   `json:"dispatched"`
	Resolution string `json:"resolution,omitempty"`
}

// DiagnosticsView is the allowlisted, pseudonymized support report. It is never
// a serialization of the custom resource or an authorization to execute.
type DiagnosticsView struct {
	ViewMeta
	CLIVersion string             `json:"cliVersion,omitempty"`
	Operation  string             `json:"operation,omitempty"`
	Target     string             `json:"target,omitempty"`
	Phase      string             `json:"phase"`
	Reason     string             `json:"reason,omitempty"`
	Checks     []ViewCheck        `json:"checks,omitempty"`
	Stages     []DiagnosticsStage `json:"stages,omitempty"`
}

// ValidateChecks implements the protocol's fail-closed ready invariant.
func ValidateChecks(ready bool, checks []ViewCheck) error {
	if len(checks) == 0 {
		if ready {
			return fmt.Errorf("ready requires successful checks")
		}
		return nil
	}
	for _, check := range checks {
		if strings.TrimSpace(check.ID) == "" {
			return fmt.Errorf("check id is required")
		}
		if check.Result != CheckPass && check.Result != CheckFail && check.Result != CheckUnknown {
			return fmt.Errorf("invalid check result %q", check.Result)
		}
		if ready && check.Result != CheckPass {
			return fmt.Errorf("ready requires every check to pass")
		}
	}
	return nil
}

func ValidateViewMeta(meta ViewMeta, expectedSchema string) error {
	if meta.SchemaVersion != expectedSchema {
		return fmt.Errorf("unsupported view schema %q", meta.SchemaVersion)
	}
	if meta.ObservedAt.IsZero() {
		return fmt.Errorf("observedAt is required")
	}
	return nil
}

func ValidatePreflightView(view PreflightView) error {
	if err := ValidateViewMeta(view.ViewMeta, PreflightViewSchemaVersion); err != nil {
		return err
	}
	return ValidateChecks(view.Ready, view.Checks)
}

func ValidateStatusView(view StatusView) error {
	if err := ValidateViewMeta(view.ViewMeta, StatusViewSchemaVersion); err != nil {
		return err
	}
	if strings.TrimSpace(view.Phase) == "" {
		return fmt.Errorf("status phase is required")
	}
	return nil
}

func ValidateApprovalPreviewView(view ApprovalPreviewView) error {
	if err := ValidateViewMeta(view.ViewMeta, ApprovalViewSchemaVersion); err != nil {
		return err
	}
	if strings.TrimSpace(view.ApprovalID) == "" || strings.TrimSpace(view.ReviewID) == "" {
		return fmt.Errorf("approval preview requires approvalID and reviewID")
	}
	return nil
}

func ValidateVerificationView(view VerificationView) error {
	if err := ValidateViewMeta(view.ViewMeta, VerificationViewSchemaVersion); err != nil {
		return err
	}
	return ValidateChecks(view.AccessVerified, view.Checks)
}

// diagnosticsCodePattern allowlists short reason/phase codes. Free-form
// messages from external systems are deliberately not representable.
var diagnosticsCodePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9._-]{0,63}$`)

// diagnosticsPseudonymPattern allowlists the local pseudonym format without
// exposing the mapping back to a real identifier.
var diagnosticsPseudonymPattern = regexp.MustCompile(`^id-[a-f0-9]{12}$`)

// diagnosticsStagePattern allowlists the protocol's fixed execution stages.
var diagnosticsStagePattern = regexp.MustCompile(`^(backup|upload|restore)$`)

// diagnosticsResolutionPattern allowlists the protocol's fixed resolutions.
var diagnosticsResolutionPattern = regexp.MustCompile(`^(ObserveExternalResult|Abort)$`)

// ValidateDiagnosticsView enforces the diagnostics allowlist. Raw identifiers,
// free-form messages and non-protocol values are rejected rather than redacted
// after the fact.
func ValidateDiagnosticsView(view DiagnosticsView) error {
	if err := ValidateViewMeta(view.ViewMeta, DiagnosticsViewSchemaVersion); err != nil {
		return err
	}
	if view.OperationUID != "" || view.TargetUID != "" || view.ReportID != "" {
		return fmt.Errorf("diagnostics must not contain raw operation, target or report identifiers")
	}
	if strings.TrimSpace(view.Phase) == "" || !diagnosticsCodePattern.MatchString(view.Phase) {
		return fmt.Errorf("diagnostics phase must be an allowlisted code")
	}
	if view.Reason != "" && !diagnosticsCodePattern.MatchString(view.Reason) {
		return fmt.Errorf("diagnostics reason must be an allowlisted code")
	}
	for _, field := range []string{view.Operation, view.Target} {
		if field != "" && !diagnosticsPseudonymPattern.MatchString(field) {
			return fmt.Errorf("diagnostics identifier must be a local pseudonym")
		}
	}
	if err := ValidateChecks(false, view.Checks); err != nil {
		return err
	}
	for _, check := range view.Checks {
		if !diagnosticsCodePattern.MatchString(check.ID) {
			return fmt.Errorf("diagnostics check id must be an allowlisted code")
		}
		if check.Reason != "" && !diagnosticsCodePattern.MatchString(check.Reason) {
			return fmt.Errorf("diagnostics check reason must be an allowlisted code")
		}
	}
	for _, stage := range view.Stages {
		if !diagnosticsStagePattern.MatchString(stage.Stage) {
			return fmt.Errorf("diagnostics stage %q is not allowed", stage.Stage)
		}
		if stage.Request != "" && !diagnosticsPseudonymPattern.MatchString(stage.Request) {
			return fmt.Errorf("diagnostics stage request must be a local pseudonym")
		}
		if stage.Resolution != "" && !diagnosticsResolutionPattern.MatchString(stage.Resolution) {
			return fmt.Errorf("diagnostics resolution %q is not allowed", stage.Resolution)
		}
	}
	return nil
}
