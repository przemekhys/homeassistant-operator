package v1alpha1

import (
	"context"
	"strings"
	"testing"

	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestDispatchAfterAbort(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	items := []hav1alpha1.MigrationVerificationItem{{Kind: "TodoItems", ID: "todo.test", ExpectedDigest: digest}}
	verification, err := migrationprotocol.VerificationDigest(items)
	if err != nil {
		t.Fatal(err)
	}
	r := hav1alpha1.MigrationExecutionRequest{Version: "v1", Stage: "upload", OperationUID: "op", SourceID: "source", Target: hav1alpha1.MigrationTarget{Name: "target", UID: "target"}, ReportID: "report", ScopeDigest: digest, VerificationDigest: verification, ArchiveRef: &hav1alpha1.MigrationObjectReference{Name: "archive", UID: "archive"}, ArchiveDigest: digest, ArchivePVCUID: "pvc"}
	r.RequestID, err = migrationprotocol.RequestID(r)
	if err != nil {
		t.Fatal(err)
	}
	attempt := hav1alpha1.MigrationExecutionAttempt{Stage: r.Stage, RequestID: r.RequestID}
	old := &hav1alpha1.HomeAssistantMigration{ObjectMeta: metav1.ObjectMeta{UID: "op"}, Spec: hav1alpha1.HomeAssistantMigrationSpec{ExecutionProtocol: "v1", SourceID: r.SourceID, Target: r.Target, ReportID: r.ReportID, Verification: items, ExecutionRequests: []hav1alpha1.MigrationExecutionRequest{r}, ExecutionAttempts: []hav1alpha1.MigrationExecutionAttempt{attempt}, Resolutions: []hav1alpha1.MigrationResolution{{Version: "v1", Stage: r.Stage, RequestID: r.RequestID, Decision: "Abort"}}}}
	v := &HomeAssistantMigrationCustomValidator{}
	current := old.DeepCopy()
	current.Spec.ExecutionDispatches = []hav1alpha1.MigrationExecutionAttempt{attempt}
	if _, err := v.ValidateUpdate(context.Background(), old, current); err == nil || !strings.Contains(err.Error(), "after abort") {
		t.Fatalf("new dispatch after abort: %v", err)
	}
	old.Spec.ExecutionDispatches = []hav1alpha1.MigrationExecutionAttempt{attempt}
	current = old.DeepCopy()
	if _, err := v.ValidateUpdate(context.Background(), old, current); err != nil {
		t.Fatalf("existing dispatch rejected: %v", err)
	}
}

func TestExecutionHistoryRejectsManufacturedDispatchAndApprovalMutation(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	verification := []hav1alpha1.MigrationVerificationItem{{Kind: "TodoItems", ID: "todo.test", ExpectedDigest: digest}}
	requestDigest, err := migrationprotocol.VerificationDigest(verification)
	if err != nil {
		t.Fatal(err)
	}
	request := hav1alpha1.MigrationExecutionRequest{
		Version: "v1", Stage: "backup", OperationUID: "op", SourceID: "source",
		Target: hav1alpha1.MigrationTarget{Name: "target", UID: "target"}, ReportID: "report",
		ScopeDigest: digest, VerificationDigest: requestDigest,
	}
	request.RequestID, err = migrationprotocol.RequestID(request)
	if err != nil {
		t.Fatal(err)
	}
	attempt := hav1alpha1.MigrationExecutionAttempt{Stage: "backup", RequestID: request.RequestID}
	old := &hav1alpha1.HomeAssistantMigration{ObjectMeta: metav1.ObjectMeta{UID: "op"}, Spec: hav1alpha1.HomeAssistantMigrationSpec{
		ExecutionProtocol: "v1", SourceID: "source", Target: request.Target, ReportID: "report",
		Verification: verification, ExecutionRequests: []hav1alpha1.MigrationExecutionRequest{request},
		ExecutionAttempts: []hav1alpha1.MigrationExecutionAttempt{attempt},
		Approvals:         []hav1alpha1.MigrationApproval{{ID: "backup", Digest: "report", Approved: true}},
	}}
	validator := &HomeAssistantMigrationCustomValidator{}

	manufactured := old.DeepCopy()
	manufactured.Spec.ExecutionDispatches = []hav1alpha1.MigrationExecutionAttempt{{Stage: "restore", RequestID: "sha256:forged"}}
	if _, err := validator.ValidateUpdate(context.Background(), old, manufactured); err == nil ||
		!strings.Contains(err.Error(), "dispatch requires an accepted attempt") {
		t.Fatalf("manufactured dispatch accepted: %v", err)
	}

	mutatedApproval := old.DeepCopy()
	mutatedApproval.Spec.Approvals[0].Approved = false
	if _, err := validator.ValidateUpdate(context.Background(), old, mutatedApproval); err == nil ||
		!strings.Contains(err.Error(), "approvals are immutable") {
		t.Fatalf("approval mutation accepted: %v", err)
	}

	valid := old.DeepCopy()
	valid.Spec.ExecutionDispatches = []hav1alpha1.MigrationExecutionAttempt{attempt}
	if err := validateExecutionHistoryTransition(old, valid); err != nil {
		t.Fatalf("valid dispatch transition rejected: %v", err)
	}
	laterApproval := old.DeepCopy()
	laterApproval.Spec.Approvals = append(laterApproval.Spec.Approvals, hav1alpha1.MigrationApproval{ID: "source-stop", Approved: true})
	if err := validateExecutionHistoryTransition(old, laterApproval); err != nil {
		t.Fatalf("later lifecycle approval rejected: %v", err)
	}
}

func TestCreateRejectsExecutionHistory(t *testing.T) {
	base := &hav1alpha1.HomeAssistantMigration{Spec: hav1alpha1.HomeAssistantMigrationSpec{
		SourceID: "source", Target: hav1alpha1.MigrationTarget{Name: "target", UID: "target"},
	}}
	v := &HomeAssistantMigrationCustomValidator{}
	if _, err := v.ValidateCreate(context.Background(), base); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*hav1alpha1.HomeAssistantMigration){
		func(m *hav1alpha1.HomeAssistantMigration) {
			m.Spec.ExecutionRequests = []hav1alpha1.MigrationExecutionRequest{{}}
		},
		func(m *hav1alpha1.HomeAssistantMigration) {
			m.Spec.ExecutionAttempts = []hav1alpha1.MigrationExecutionAttempt{{}}
		},
		func(m *hav1alpha1.HomeAssistantMigration) {
			m.Spec.ExecutionDispatches = []hav1alpha1.MigrationExecutionAttempt{{}}
		},
		func(m *hav1alpha1.HomeAssistantMigration) {
			m.Spec.ProxyCredentialBinding = &hav1alpha1.MigrationProxyCredentialBinding{}
		},
	} {
		current := base.DeepCopy()
		mutate(current)
		if _, err := v.ValidateCreate(context.Background(), current); err == nil || !strings.Contains(err.Error(), "new migration cannot contain execution records") {
			t.Fatalf("expected execution history rejection, got %v", err)
		}
	}
}

func TestVerificationSetComparisonIgnoresOrderOnly(t *testing.T) {
	a := []hav1alpha1.MigrationVerificationItem{{Kind: "TodoItems", ID: "a", ExpectedDigest: "one"}, {Kind: "TodoItems", ID: "b", ExpectedDigest: "two"}}
	b := []hav1alpha1.MigrationVerificationItem{a[1], a[0]}
	if !sameVerificationSet(a, b) {
		t.Fatal("reordered set rejected")
	}
	b[0].ExpectedDigest = "changed"
	if sameVerificationSet(a, b) {
		t.Fatal("changed verification accepted")
	}
	b[0] = b[1]
	if sameVerificationSet(a, b) {
		t.Fatal("duplicate verification accepted")
	}
}

func TestProxyCredentialBindingIsImmutableAndCancellationAware(t *testing.T) {
	validator := &HomeAssistantMigrationCustomValidator{}
	digest := "sha256:" + strings.Repeat("a", 64)
	items := []hav1alpha1.MigrationVerificationItem{{Kind: "TodoItems", ID: "todo.test", ExpectedDigest: digest}}
	verification, err := migrationprotocol.VerificationDigest(items)
	if err != nil {
		t.Fatal(err)
	}
	r := hav1alpha1.MigrationExecutionRequest{Version: "v1", Stage: "upload", OperationUID: "op", SourceID: "source", Target: hav1alpha1.MigrationTarget{Name: "target", UID: "target"}, ReportID: "report", ScopeDigest: digest, VerificationDigest: verification, ArchiveRef: &hav1alpha1.MigrationObjectReference{Name: "archive", UID: "archive"}, ArchiveDigest: digest, ArchivePVCUID: "pvc"}
	r.RequestID, err = migrationprotocol.RequestID(r)
	if err != nil {
		t.Fatal(err)
	}
	old := &hav1alpha1.HomeAssistantMigration{ObjectMeta: metav1.ObjectMeta{UID: "op"}, Spec: hav1alpha1.HomeAssistantMigrationSpec{ExecutionProtocol: "v1", SourceID: r.SourceID, Target: r.Target, ReportID: r.ReportID, Verification: items, ExecutionRequests: []hav1alpha1.MigrationExecutionRequest{r}}}
	changed := old.DeepCopy()
	changed.Spec.ProxyCredentialBinding = &hav1alpha1.MigrationProxyCredentialBinding{Version: "v1", RequestID: r.RequestID, Bundle: hav1alpha1.MigrationObjectReference{Name: "bundle", UID: "uid"}, BundleResourceVersion: "1", Claim: hav1alpha1.MigrationObjectReference{Name: "claim", UID: "uid"}}
	if _, err := validator.ValidateUpdate(context.Background(), old, changed); err != nil {
		t.Fatalf("valid binding rejected: %v", err)
	}
	cancelled := changed.DeepCopy()
	cancelled.Spec.CancelRequested = true
	if _, err := validator.ValidateUpdate(context.Background(), old, cancelled); err == nil || !strings.Contains(err.Error(), "binding is blocked") {
		t.Fatalf("binding after cancellation: %v", err)
	}
	old = changed.DeepCopy()
	changed = old.DeepCopy()
	changed.Spec.ProxyCredentialBinding = nil
	if _, err := validator.ValidateUpdate(context.Background(), old, changed); err == nil {
		t.Fatal("removed proxy binding accepted")
	}
}

func TestValidateHomeAssistantMigration(t *testing.T) {
	valid := &hav1alpha1.HomeAssistantMigration{
		Spec: hav1alpha1.HomeAssistantMigrationSpec{
			SourceID: "source",
			Target:   hav1alpha1.MigrationTarget{Name: "target", UID: "uid"},
			Archive: &hav1alpha1.MigrationArchive{
				BackupID: "backup",
				AgentID:  "backup.local",
				Digest:   "archive",
			},
			RestoreScopeDigest: "scope",
			Approvals: []hav1alpha1.MigrationApproval{
				{
					ID:            "restore",
					Digest:        "digest",
					TargetUID:     "uid",
					ArchiveDigest: "archive",
					ScopeDigest:   "scope",
					Approved:      true,
				},
			},
		},
	}
	if err := validateHomeAssistantMigration(valid); err != nil {
		t.Fatal(err)
	}
	valid.Spec.Approvals = append(valid.Spec.Approvals, valid.Spec.Approvals[0])
	if err := validateHomeAssistantMigration(valid); err == nil {
		t.Fatal("duplicate approval was accepted")
	}
}

func TestSourceTokenReferenceMustBeRequiredAndComplete(t *testing.T) {
	optional := true
	for _, ref := range []*corev1.SecretKeySelector{
		{LocalObjectReference: corev1.LocalObjectReference{Name: ""}, Key: "token"},
		{LocalObjectReference: corev1.LocalObjectReference{Name: "source"}, Key: ""},
		{LocalObjectReference: corev1.LocalObjectReference{Name: "source"}, Key: "token", Optional: &optional},
	} {
		migration := &hav1alpha1.HomeAssistantMigration{Spec: hav1alpha1.HomeAssistantMigrationSpec{SourceID: "source", Target: hav1alpha1.MigrationTarget{Name: "target", UID: "uid"}, SourceTokenSecretRef: ref}}
		if err := validateHomeAssistantMigration(migration); err == nil {
			t.Fatalf("accepted invalid reference: %#v", ref)
		}
	}
}

func TestTargetVerificationCredentialMustBePinnedAndSeparate(t *testing.T) {
	op := &hav1alpha1.HomeAssistantMigration{Spec: hav1alpha1.HomeAssistantMigrationSpec{
		SourceID: "source", Target: hav1alpha1.MigrationTarget{Name: "target", UID: "uid"},
		SourceTokenSecretRef: &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: "source"}, Key: "token"},
		RecoveryKeySecretRef: &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: "recovery"}, Key: "key"},
	}}
	for _, identity := range []hav1alpha1.MigrationSecretIdentity{
		{Name: "target", Key: "token", UID: "uid"},
		{Name: "source", Key: "token", UID: "uid", ResourceVersion: "1"},
		{Name: "recovery", Key: "token", UID: "uid", ResourceVersion: "1"},
	} {
		op.Spec.TargetVerificationCredential = &identity
		if err := validateHomeAssistantMigration(op); err == nil {
			t.Fatalf("accepted invalid target identity: %#v", identity)
		}
	}
	op.Spec.TargetVerificationCredential = &hav1alpha1.MigrationSecretIdentity{Name: "target", Key: "token", UID: "uid", ResourceVersion: "1"}
	if err := validateHomeAssistantMigration(op); err != nil {
		t.Fatal(err)
	}
}

func TestRecoveryKeyReferenceMustBeRequiredAndComplete(t *testing.T) {
	optional := true
	for _, ref := range []*corev1.SecretKeySelector{
		{LocalObjectReference: corev1.LocalObjectReference{Name: ""}, Key: "key"},
		{LocalObjectReference: corev1.LocalObjectReference{Name: "recovery"}, Key: ""},
		{LocalObjectReference: corev1.LocalObjectReference{Name: "recovery"}, Key: "key", Optional: &optional},
	} {
		migration := &hav1alpha1.HomeAssistantMigration{Spec: hav1alpha1.HomeAssistantMigrationSpec{
			SourceID: "source", Target: hav1alpha1.MigrationTarget{Name: "target", UID: "uid"}, RecoveryKeySecretRef: ref,
		}}
		if err := validateHomeAssistantMigration(migration); err == nil {
			t.Fatal("accepted invalid recovery reference")
		}
	}
}

func TestApprovedBackupRequiresMatchingReportTargetAndScope(t *testing.T) {
	migration := &hav1alpha1.HomeAssistantMigration{Spec: hav1alpha1.HomeAssistantMigrationSpec{
		SourceID: "source", Target: hav1alpha1.MigrationTarget{Name: "target", UID: "uid"},
		ReportID: "report", BackupScopeDigest: "scope",
		Approvals: []hav1alpha1.MigrationApproval{{ID: "backup", Approved: true,
			Digest: "report", TargetUID: "uid", ScopeDigest: "scope"}},
	}}
	if err := validateHomeAssistantMigration(migration); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*hav1alpha1.MigrationApproval){
		func(a *hav1alpha1.MigrationApproval) { a.Digest = "other" },
		func(a *hav1alpha1.MigrationApproval) { a.TargetUID = "other" },
		func(a *hav1alpha1.MigrationApproval) { a.ScopeDigest = "other" },
	} {
		candidate := migration.DeepCopy()
		mutate(&candidate.Spec.Approvals[0])
		if err := validateHomeAssistantMigration(candidate); err == nil {
			t.Fatal("accepted unbound backup approval")
		}
	}
}

func TestAdditionalApprovalsRequireBoundInputs(t *testing.T) {
	base := &hav1alpha1.HomeAssistantMigration{Spec: hav1alpha1.HomeAssistantMigrationSpec{
		SourceID: "source", Target: hav1alpha1.MigrationTarget{Name: "target", UID: "uid"}, ReportID: "report", BackupScopeDigest: "scope",
		Archive: &hav1alpha1.MigrationArchive{BackupID: "backup", AgentID: "agent", Digest: "archive"},
	}}
	for _, approval := range []hav1alpha1.MigrationApproval{
		{ID: "backup-settings-stable", Approved: true, Digest: "report", ScopeDigest: "scope", TargetUID: "uid"},
		{ID: "resume", Approved: true, Digest: "verification", ArchiveDigest: "archive", TargetUID: "uid"},
		{ID: "manual-cutover", Approved: true, Digest: "verification", ArchiveDigest: "archive", TargetUID: "uid"},
	} {
		m := base.DeepCopy()
		m.Spec.Approvals = []hav1alpha1.MigrationApproval{approval}
		if err := validateHomeAssistantMigration(m); err != nil {
			t.Fatalf("%s: %v", approval.ID, err)
		}
		m.Spec.Approvals[0].TargetUID = "other"
		if err := validateHomeAssistantMigration(m); err == nil {
			t.Fatalf("%s: accepted another target", approval.ID)
		}
	}
}

func TestVerificationItemsMustBeCompleteAndUnique(t *testing.T) {
	m := &hav1alpha1.HomeAssistantMigration{Spec: hav1alpha1.HomeAssistantMigrationSpec{
		SourceID: "source", Target: hav1alpha1.MigrationTarget{Name: "target", UID: "uid"},
		Verification: []hav1alpha1.MigrationVerificationItem{{Kind: "EntityRegistryIdentity", ID: "sensor.example", ExpectedDigest: "sha256:" + strings.Repeat("a", 64)}},
	}}
	if err := validateHomeAssistantMigration(m); err != nil {
		t.Fatal(err)
	}
	m.Spec.Verification = append(m.Spec.Verification, m.Spec.Verification[0])
	if err := validateHomeAssistantMigration(m); err == nil {
		t.Fatal("accepted duplicate verification item")
	}
	m.Spec.Verification = m.Spec.Verification[:1]
	m.Spec.Verification[0].ExpectedDigest = ""
	if err := validateHomeAssistantMigration(m); err == nil {
		t.Fatal("accepted verification without expected digest")
	}
}

func TestMigrationReportAndBackupScopeAreImmutable(t *testing.T) {
	old := &hav1alpha1.HomeAssistantMigration{Spec: hav1alpha1.HomeAssistantMigrationSpec{
		SourceID: "source", Target: hav1alpha1.MigrationTarget{Name: "target", UID: "uid"},
		ReportID: "report", BackupScopeDigest: "scope",
	}}
	validator := &HomeAssistantMigrationCustomValidator{}
	for _, mutate := range []func(*hav1alpha1.HomeAssistantMigration){
		func(m *hav1alpha1.HomeAssistantMigration) { m.Spec.ReportID = "other" },
		func(m *hav1alpha1.HomeAssistantMigration) { m.Spec.BackupScopeDigest = "other" },
		func(m *hav1alpha1.HomeAssistantMigration) { m.Spec.BackupScopeDigest = "" },
	} {
		current := old.DeepCopy()
		mutate(current)
		if _, err := validator.ValidateUpdate(context.Background(), old, current); err == nil {
			t.Fatal("accepted changed report or backup scope")
		}
	}
}

func TestResolutionValidationAndAppendOnly(t *testing.T) {
	validator := &HomeAssistantMigrationCustomValidator{}
	old := &hav1alpha1.HomeAssistantMigration{Spec: hav1alpha1.HomeAssistantMigrationSpec{
		SourceID: "source", Target: hav1alpha1.MigrationTarget{Name: "target", UID: "uid"},
		Resolutions: []hav1alpha1.MigrationResolution{{Version: "v1", RequestID: "sha256:" + strings.Repeat("a", 64), Stage: "backup", Decision: "Abort"}},
	}}
	if _, err := validator.ValidateCreate(context.Background(), old); err != nil {
		t.Fatal(err)
	}
	changed := old.DeepCopy()
	changed.Spec.Resolutions[0].Decision = "ObserveExternalResult"
	changed.Spec.Resolutions[0].EvidenceRef = &hav1alpha1.MigrationEvidenceReference{APIVersion: "v1", Kind: "ConfigMap", Name: "evidence", UID: "uid", Key: "result"}
	if _, err := validator.ValidateUpdate(context.Background(), old, changed); err == nil || !strings.Contains(err.Error(), "append-only") {
		t.Fatal("accepted changed resolution")
	}
	changed = old.DeepCopy()
	changed.Spec.Resolutions = nil
	if _, err := validator.ValidateUpdate(context.Background(), old, changed); err == nil {
		t.Fatal("accepted removed resolution")
	}
	changed = old.DeepCopy()
	changed.Spec.Resolutions = append(changed.Spec.Resolutions, hav1alpha1.MigrationResolution{Version: "v1", RequestID: "sha256:" + strings.Repeat("b", 64), Stage: "restore", Decision: "Retry"})
	if _, err := validator.ValidateUpdate(context.Background(), old, changed); err == nil {
		t.Fatal("accepted retry")
	}
	changed = old.DeepCopy()
	changed.Spec.Resolutions = append(changed.Spec.Resolutions, hav1alpha1.MigrationResolution{Version: "v1", RequestID: "sha256:" + strings.Repeat("b", 64), Stage: "restore", Decision: "ObserveExternalResult", EvidenceRef: &hav1alpha1.MigrationEvidenceReference{APIVersion: "v1", Kind: "ConfigMap", Name: "https://user:password@example.test", UID: "uid", Key: "result"}})
	if _, err := validator.ValidateUpdate(context.Background(), old, changed); err == nil {
		t.Fatal("accepted credential-bearing evidence reference")
	}
	old.Spec.Resolutions = append(old.Spec.Resolutions, hav1alpha1.MigrationResolution{Version: "v1", RequestID: "sha256:" + strings.Repeat("b", 64), Stage: "restore", Decision: "Abort"})
	changed = old.DeepCopy()
	changed.Spec.Resolutions[0], changed.Spec.Resolutions[1] = changed.Spec.Resolutions[1], changed.Spec.Resolutions[0]
	if _, err := validator.ValidateUpdate(context.Background(), old, changed); err != nil {
		t.Fatalf("reordered set rejected: %v", err)
	}
}

func TestSourceEndpointRejectsCredentials(t *testing.T) {
	for _, endpoint := range []string{"https://user:password@example.test", "https://example.test/?token=secret", "https://example.test/#secret", "file:///tmp/source"} {
		m := &hav1alpha1.HomeAssistantMigration{Spec: hav1alpha1.HomeAssistantMigrationSpec{SourceID: endpoint, Target: hav1alpha1.MigrationTarget{Name: "target", UID: "uid"}, SourceEndpoint: endpoint}}
		if err := validateHomeAssistantMigration(m); err == nil {
			t.Fatalf("accepted unsafe source endpoint %q", endpoint)
		}
	}
}

func TestSourceEndpointMustMatchApprovedSourceIdentity(t *testing.T) {
	m := &hav1alpha1.HomeAssistantMigration{Spec: hav1alpha1.HomeAssistantMigrationSpec{
		SourceID: "https://source.example.test", SourceEndpoint: "https://other.example.test",
		Target: hav1alpha1.MigrationTarget{Name: "target", UID: "uid"},
	}}
	if err := validateHomeAssistantMigration(m); err == nil {
		t.Fatal("accepted endpoint unrelated to source identity")
	}
	m.Spec.SourceEndpoint = m.Spec.SourceID
	if err := validateHomeAssistantMigration(m); err != nil {
		t.Fatal(err)
	}
}

func TestAcceptedRequestAnnotationCannotBeChanged(t *testing.T) {
	old := &hav1alpha1.HomeAssistantMigration{Spec: hav1alpha1.HomeAssistantMigrationSpec{SourceID: "source", Target: hav1alpha1.MigrationTarget{Name: "target", UID: "uid"}}}
	old.Annotations = map[string]string{"ha.homeassistant.io/migration-request-backup": "accepted"}
	current := old.DeepCopy()
	delete(current.Annotations, "ha.homeassistant.io/migration-request-backup")
	if _, err := (&HomeAssistantMigrationCustomValidator{}).ValidateUpdate(context.Background(), old, current); err == nil {
		t.Fatal("accepted deletion of request")
	}
}

func TestAcceptedBackupInputsCannotBeChanged(t *testing.T) {
	old := &hav1alpha1.HomeAssistantMigration{Spec: hav1alpha1.HomeAssistantMigrationSpec{
		SourceID: "https://source.example", SourceEndpoint: "https://source.example", Target: hav1alpha1.MigrationTarget{Name: "target", UID: "uid"},
		ArchiveStorage: &hav1alpha1.MigrationArchiveStorage{PVCName: "archive", DescriptorName: "descriptor"},
	}}
	old.Annotations = map[string]string{"ha.homeassistant.io/migration-request-backup": "accepted"}
	current := old.DeepCopy()
	current.Spec.ArchiveStorage.PVCName = "different"
	if _, err := (&HomeAssistantMigrationCustomValidator{}).ValidateUpdate(context.Background(), old, current); err == nil {
		t.Fatal("accepted changed archive storage")
	}
}
