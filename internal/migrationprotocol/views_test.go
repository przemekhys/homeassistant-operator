package migrationprotocol

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestViewChecksAreFailClosed(t *testing.T) {
	for _, tc := range []struct {
		name   string
		ready  bool
		checks []ViewCheck
		valid  bool
	}{
		{"all pass", true, []ViewCheck{{ID: "a", Result: CheckPass}, {ID: "b", Result: CheckPass}}, true},
		{"unknown blocks ready", true, []ViewCheck{{ID: "a", Result: CheckUnknown}}, false},
		{"failure blocks ready", true, []ViewCheck{{ID: "a", Result: CheckFail}}, false},
		{"unknown non-ready", false, []ViewCheck{{ID: "a", Result: CheckUnknown}}, true},
		{"bad literal", false, []ViewCheck{{ID: "a", Result: "Maybe"}}, false},
		{"empty blocks ready", true, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateChecks(tc.ready, tc.checks)
			if (err == nil) != tc.valid {
				t.Fatalf("ValidateChecks(%v, %#v) = %v", tc.ready, tc.checks, err)
			}
		})
	}
}

func TestDiagnosticsCheckReasonsMustBeCodes(t *testing.T) {
	view := DiagnosticsView{
		ViewMeta: ViewMeta{SchemaVersion: DiagnosticsViewSchemaVersion, ObservedAt: time.Now()},
		Phase:    "Blocked",
		Checks:   []ViewCheck{{ID: "target", Result: CheckUnknown}},
	}
	if err := ValidateDiagnosticsView(view); err != nil {
		t.Fatal(err)
	}
	view.Checks[0].Reason = "token=unsafe secret"
	if err := ValidateDiagnosticsView(view); err == nil {
		t.Fatal("unsafe check reason accepted")
	}
}

func TestViewMetadataRequiresKnownSchemaAndObservation(t *testing.T) {
	valid := ViewMeta{SchemaVersion: PreflightViewSchemaVersion, ObservedAt: time.Now()}
	if err := ValidateViewMeta(valid, PreflightViewSchemaVersion); err != nil {
		t.Fatal(err)
	}
	if err := ValidateViewMeta(ViewMeta{SchemaVersion: "v0", ObservedAt: time.Now()}, PreflightViewSchemaVersion); err == nil {
		t.Fatal("unknown schema accepted")
	}
	if err := ValidateViewMeta(ViewMeta{SchemaVersion: PreflightViewSchemaVersion}, PreflightViewSchemaVersion); err == nil {
		t.Fatal("missing observation accepted")
	}
}

func TestStatusProjectionIsNotAuthorizationAndContainsNoSecret(t *testing.T) {
	view := struct {
		ViewMeta
		Checks []ViewCheck `json:"checks"`
		Ready  bool        `json:"ready"`
	}{
		ViewMeta: ViewMeta{SchemaVersion: StatusViewSchemaVersion, ObservedAt: time.Now(), OperationUID: "operation"},
		Checks:   []ViewCheck{{ID: "isolation", Result: CheckPass}},
		Ready:    true,
	}
	raw, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"token", "secret", "credential", "authorization"} {
		if strings.Contains(strings.ToLower(string(raw)), forbidden) {
			t.Fatalf("projection leaked %q: %s", forbidden, raw)
		}
	}
	if err := ValidateChecks(view.Ready, view.Checks); err != nil {
		t.Fatal(err)
	}
	// A readable status cannot stand in for a durable approval or dispatch.
	if strings.Contains(string(raw), "approval") || strings.Contains(string(raw), "dispatch") {
		t.Fatalf("status must not authorize execution: %s", raw)
	}
}

func TestFiveProjectionTypesHaveStableSchemaVersions(t *testing.T) {
	now := time.Now()
	views := []struct {
		name string
		raw  any
	}{
		{"preflight", PreflightView{ViewMeta: ViewMeta{SchemaVersion: PreflightViewSchemaVersion, ObservedAt: now}}},
		{"status", StatusView{ViewMeta: ViewMeta{SchemaVersion: StatusViewSchemaVersion, ObservedAt: now}}},
		{"approval", ApprovalPreviewView{ViewMeta: ViewMeta{SchemaVersion: ApprovalViewSchemaVersion, ObservedAt: now}}},
		{"verification", VerificationView{ViewMeta: ViewMeta{SchemaVersion: VerificationViewSchemaVersion, ObservedAt: now}}},
		{"diagnostics", DiagnosticsView{ViewMeta: ViewMeta{SchemaVersion: DiagnosticsViewSchemaVersion, ObservedAt: now}}},
	}
	for _, view := range views {
		t.Run(view.name, func(t *testing.T) {
			raw, err := json.Marshal(view.raw)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(raw), `"schemaVersion":"migration-`) ||
				!strings.Contains(string(raw), `"observedAt"`) {
				t.Fatalf("versioned projection missing metadata: %s", raw)
			}
		})
	}
}

func TestProjectionValidatorsRejectIncompleteViews(t *testing.T) {
	now := time.Now()
	if err := ValidatePreflightView(PreflightView{ViewMeta: ViewMeta{SchemaVersion: PreflightViewSchemaVersion, ObservedAt: now}, Ready: true}); err == nil {
		t.Fatal("ready preflight without checks accepted")
	}
	if err := ValidateStatusView(StatusView{ViewMeta: ViewMeta{SchemaVersion: StatusViewSchemaVersion, ObservedAt: now}}); err == nil {
		t.Fatal("empty status phase accepted")
	}
	if err := ValidateApprovalPreviewView(ApprovalPreviewView{ViewMeta: ViewMeta{SchemaVersion: ApprovalViewSchemaVersion, ObservedAt: now}}); err == nil {
		t.Fatal("incomplete approval preview accepted")
	}
	if err := ValidateVerificationView(VerificationView{ViewMeta: ViewMeta{SchemaVersion: VerificationViewSchemaVersion, ObservedAt: now}, AccessVerified: true}); err == nil {
		t.Fatal("verified result without checks accepted")
	}
	if err := ValidateDiagnosticsView(DiagnosticsView{ViewMeta: ViewMeta{SchemaVersion: DiagnosticsViewSchemaVersion, ObservedAt: now}}); err == nil {
		t.Fatal("empty diagnostics phase accepted")
	}
}
