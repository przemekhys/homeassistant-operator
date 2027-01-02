package v1alpha1

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	admissionv1 "k8s.io/api/admission/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
	"github.com/przemekhys/homeassistant-operator/internal/telemetry"
)

// MigrationExecutionAdmission restricts mutation of controller-owned execution
// history. It is an additional identity boundary to the object validator.
type MigrationExecutionAdmission struct {
	OperatorUsername string
	// CLIUsernames holds Kubernetes authenticated usernames (including
	// service-account usernames and interactive/OIDC usernames).
	CLIUsernames map[string]struct{}
	// CLIGroups holds authenticated groups. Group membership is read from the
	// admission request, never from client-supplied object data.
	CLIGroups       map[string]struct{}
	WorkerUsernames map[string]struct{}
	StageWorkers    map[string]string
	decoder         admission.Decoder
}

// MigrationAdmissionIdentities configures the identity boundary for migration
// execution history. Empty CLI lists admit no CLI approvers; operators must opt
// in explicitly. The operator identity remains the only writer of status.
type MigrationAdmissionIdentities struct {
	OperatorUsername string
	CLIUsernames     []string
	CLIGroups        []string
	WorkerUsernames  []string
	WorkerBase       string
}

// SetupMigrationExecutionAdmissionWithManager keeps the service-account-only
// signature for existing callers.
func SetupMigrationExecutionAdmissionWithManager(
	mgr ctrl.Manager,
	operatorUsername string,
	cliUsernames []string,
	workerUsernames []string,
	workerBase ...string,
) error {
	base := ""
	if len(workerBase) > 0 {
		base = workerBase[0]
	}
	return SetupMigrationExecutionAdmission(mgr, MigrationAdmissionIdentities{
		OperatorUsername: operatorUsername,
		CLIUsernames:     cliUsernames,
		WorkerUsernames:  workerUsernames,
		WorkerBase:       base,
	})
}

func SetupMigrationExecutionAdmission(mgr ctrl.Manager, identities MigrationAdmissionIdentities) error {
	if strings.TrimSpace(identities.OperatorUsername) == "" {
		return fmt.Errorf("migration execution operator identity unavailable")
	}
	workers := trimIdentitySet(identities.WorkerUsernames)
	if len(workers) == 0 {
		return fmt.Errorf("migration execution worker identities unavailable")
	}
	cli := trimIdentitySet(identities.CLIUsernames)
	groups := trimIdentitySet(identities.CLIGroups)
	base := identities.WorkerBase
	if base == "" {
		base = "migration-worker-backup"
	}
	stages, err := stageWorkerMap(identities.WorkerUsernames, base)
	if err != nil {
		return err
	}
	handler := &MigrationExecutionAdmission{
		OperatorUsername: identities.OperatorUsername,
		CLIUsernames:     cli,
		CLIGroups:        groups,
		WorkerUsernames:  workers,
		StageWorkers:     stages,
		decoder:          admission.NewDecoder(mgr.GetScheme()),
	}
	mgr.GetWebhookServer().Register("/validate-migration-execution", &admission.Webhook{Handler: telemetry.NewTracedAdmissionHandler("migration-execution", handler)})
	return nil
}

func trimIdentitySet(values []string) map[string]struct{} {
	set := make(map[string]struct{}, len(values))
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			set[value] = struct{}{}
		}
	}
	return set
}

func (h *MigrationExecutionAdmission) Handle(_ context.Context, req admission.Request) admission.Response {
	if req.Kind.Group == "" && req.Kind.Kind == "ConfigMap" &&
		(req.Operation == admissionv1.Create || req.Operation == admissionv1.Update) {
		return h.handleEvidenceConfigMap(req)
	}
	if req.Kind.Group != "ha.homeassistant.io" || req.Kind.Kind != "HomeAssistantMigration" ||
		req.Operation != admissionv1.Update {
		return admission.Allowed("request does not mutate migration execution history")
	}
	var old, current hav1alpha1.HomeAssistantMigration
	if err := h.decoder.DecodeRaw(req.OldObject, &old); err != nil {
		return admission.Errored(400, fmt.Errorf("decode old migration: %w", err))
	}
	if err := h.decoder.Decode(req, &current); err != nil {
		return admission.Errored(400, fmt.Errorf("decode migration: %w", err))
	}
	if req.SubResource == "status" && req.UserInfo.Username != h.OperatorUsername {
		return admission.Denied("migration status may only be mutated by the operator")
	}
	if !executionHistoryChanged(&old, &current) {
		return admission.Allowed("execution history unchanged")
	}
	if req.UserInfo.Username == h.OperatorUsername {
		return admission.Allowed("operator mutates migration execution history")
	}
	if identityAllowed(h.WorkerUsernames, req.UserInfo.Username, req.Namespace) &&
		workerMayAppendOnlyDispatch(&old, &current) &&
		h.workerOwnsNewDispatch(req.UserInfo.Username, req.Namespace, &old, &current) {
		return admission.Allowed("migration worker appends an approved dispatch")
	}
	if identityAllowedForRequest(h.CLIUsernames, h.CLIGroups, req) {
		if cliMayAcknowledgeRetry(&old, &current) {
			return admission.Allowed("migration CLI acknowledges retry risk")
		}
		if cliMayAppendBackupObservation(&old, &current) {
			return admission.Allowed("migration CLI requests a backup observation")
		}
		if cliMayAppendOnlyApproval(&old, &current) {
			return admission.Allowed("migration CLI records an approved lifecycle stage")
		}
		return admission.Denied("migration CLI may not mutate controller-owned execution history")
	}
	return admission.Denied("migration execution history may only be mutated by the operator or an approved worker dispatch")
}

// cliMayAcknowledgeRetry permits only the atomic risk decision, not a dispatch.
// The controller independently verifies the referenced original operation.
func cliMayAcknowledgeRetry(old, current *hav1alpha1.HomeAssistantMigration) bool {
	if old.UID == "" || old.UID != current.UID || old.Spec.RetryOf != nil || current.Spec.RetryOf == nil ||
		old.Spec.CancelRequested || !old.DeletionTimestamp.IsZero() || migrationprotocol.AbortRequested(old) ||
		old.Spec.ExecutionProtocol != "v1" || migrationprotocol.ValidateAccepted(old) != nil ||
		len(old.Spec.ExecutionRequests) != 0 || len(old.Spec.ExecutionAttempts) != 0 || len(old.Spec.ExecutionDispatches) != 0 ||
		old.Spec.SourceWorkload == nil || len(current.Spec.Approvals) != len(old.Spec.Approvals)+1 {
		return false
	}
	oldSpec, currentSpec := old.Spec.DeepCopy(), current.Spec.DeepCopy()
	oldSpec.RetryOf, currentSpec.RetryOf = nil, nil
	oldSpec.Approvals, currentSpec.Approvals = nil, nil
	if !equalJSON(oldSpec, currentSpec) {
		return false
	}
	for i, approval := range old.Spec.Approvals {
		if approval != current.Spec.Approvals[i] || approval.ID == "retry-risk" ||
			approval.ID == "backup" || approval.ID == "backup-settings-stable" {
			return false
		}
	}
	origin := current.Spec.RetryOf
	if origin.Name == "" || origin.Name == old.Name || origin.UID == "" || origin.UID == string(old.UID) ||
		!migrationprotocol.ValidDigest(origin.RequestID) {
		return false
	}
	vd, err := migrationprotocol.VerificationDigest(old.Spec.Verification)
	if err != nil {
		return false
	}
	expected := hav1alpha1.MigrationApproval{ID: "retry-risk", Approved: true, OperationUID: string(old.UID),
		Digest: origin.RequestID, SourceUID: old.Spec.SourceWorkload.UID, TargetUID: old.Spec.Target.UID,
		ScopeDigest: old.Spec.BackupScopeDigest, VerificationDigest: vd}
	return current.Spec.Approvals[len(old.Spec.Approvals)] == expected
}

// cliMayAppendBackupObservation admits a read-only request for an already spent
// backup dispatch. The controller still verifies the referenced evidence.
func cliMayAppendBackupObservation(old, current *hav1alpha1.HomeAssistantMigration) bool {
	if old == nil || current == nil || old.UID == "" || old.UID != current.UID ||
		old.Spec.CancelRequested || !old.DeletionTimestamp.IsZero() || migrationprotocol.AbortRequested(old) ||
		migrationprotocol.ValidateAccepted(old) != nil || migrationprotocol.ValidateAccepted(current) != nil ||
		len(current.Spec.Resolutions) != len(old.Spec.Resolutions)+1 {
		return false
	}
	oldSpec, currentSpec := old.Spec.DeepCopy(), current.Spec.DeepCopy()
	oldSpec.Resolutions, currentSpec.Resolutions = nil, nil
	if !equalJSON(oldSpec, currentSpec) {
		return false
	}
	for i := range old.Spec.Resolutions {
		if !equalJSON(old.Spec.Resolutions[i], current.Spec.Resolutions[i]) {
			return false
		}
	}
	resolution := current.Spec.Resolutions[len(old.Spec.Resolutions)]
	if resolution.Version != "v1" || resolution.Stage != "backup" ||
		resolution.Decision != "ObserveExternalResult" || !migrationprotocol.ValidDigest(resolution.RequestID) ||
		migrationprotocol.ValidateEvidenceRef(resolution.EvidenceRef) != nil {
		return false
	}
	expectedName := "migration-resolution-" + strings.TrimPrefix(resolution.RequestID, "sha256:")[:40]
	if resolution.EvidenceRef.Name != expectedName || resolution.EvidenceRef.Key != "result.json" {
		return false
	}
	for _, dispatch := range old.Spec.ExecutionDispatches {
		if dispatch.Stage == "backup" && dispatch.RequestID == resolution.RequestID {
			return true
		}
	}
	return false
}

// cliMayAppendOnlyApproval permits the public CLI to add exactly one immutable
// human approval while keeping controller-owned execution records untouched.
func cliMayAppendOnlyApproval(old, current *hav1alpha1.HomeAssistantMigration) bool {
	if isLegacyApprovalRenewal(old, current) {
		return true
	}
	oldSpec, currentSpec := old.Spec.DeepCopy(), current.Spec.DeepCopy()
	oldSpec.Approvals, currentSpec.Approvals = nil, nil
	if !equalJSON(oldSpec, currentSpec) || len(current.Spec.Approvals) != len(old.Spec.Approvals)+1 {
		return false
	}
	for i := range old.Spec.Approvals {
		if old.Spec.Approvals[i] != current.Spec.Approvals[i] {
			return false
		}
	}
	return current.Spec.Approvals[len(old.Spec.Approvals)].Approved
}

func (h *MigrationExecutionAdmission) workerOwnsNewDispatch(username, namespace string, old, current *hav1alpha1.HomeAssistantMigration) bool {
	if len(current.Spec.ExecutionDispatches) != len(old.Spec.ExecutionDispatches)+1 {
		return false
	}
	dispatch := current.Spec.ExecutionDispatches[len(old.Spec.ExecutionDispatches)]
	if len(h.StageWorkers) == 0 {
		return false
	}
	expected, found := h.StageWorkers[dispatch.Stage]
	return found && matchesServiceAccount(expected, username, namespace)
}

func matchesServiceAccount(expected, username, namespace string) bool {
	if strings.HasPrefix(expected, "system:serviceaccount:*:") {
		return namespace != "" && username == strings.Replace(expected, "*", namespace, 1)
	}
	return expected == username
}

func identityAllowed(identities map[string]struct{}, username, namespace string) bool {
	for expected := range identities {
		if matchesServiceAccount(expected, username, namespace) {
			return true
		}
	}
	return false
}

// identityAllowedForRequest accepts an explicitly configured authenticated
// username or group. Service-account entries retain their namespace wildcard
// semantics; plain usernames and groups are matched exactly.
func identityAllowedForRequest(
	usernames, groups map[string]struct{}, req admission.Request,
) bool {
	username := req.UserInfo.Username
	if identityAllowed(usernames, username, req.Namespace) {
		return true
	}
	for group := range groups {
		for _, member := range req.UserInfo.Groups {
			if group == member {
				return true
			}
		}
	}
	return false
}

func stageWorkerMap(usernames []string, base string) (map[string]string, error) {
	workers := map[string]string{}
	for _, stage := range []string{"backup", "upload", "restore"} {
		account := base
		if strings.HasSuffix(base, "-backup") && stage != "backup" {
			account = strings.TrimSuffix(base, "-backup") + "-" + stage
		}
		for _, username := range usernames {
			username = strings.TrimSpace(username)
			if strings.HasSuffix(username, ":"+account) {
				if workers[stage] != "" && workers[stage] != username {
					return nil, fmt.Errorf("multiple identities for migration %s worker", stage)
				}
				workers[stage] = username
			}
		}
		if workers[stage] == "" {
			return nil, fmt.Errorf("identity unavailable for migration %s worker", stage)
		}
	}
	return workers, nil
}

func (h *MigrationExecutionAdmission) handleEvidenceConfigMap(req admission.Request) admission.Response {
	var object struct {
		Metadata struct {
			Labels map[string]string `json:"labels"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(req.Object.Raw, &object); err != nil {
		return admission.Errored(400, fmt.Errorf("decode migration evidence configmap: %w", err))
	}
	_, evidence := object.Metadata.Labels["ha.homeassistant.io/migration-uid"]
	if req.Operation == admissionv1.Update {
		var old struct {
			Metadata struct {
				Labels map[string]string `json:"labels"`
			} `json:"metadata"`
		}
		if err := json.Unmarshal(req.OldObject.Raw, &old); err != nil {
			return admission.Errored(400, fmt.Errorf("decode old migration evidence configmap: %w", err))
		}
		_, oldEvidence := old.Metadata.Labels["ha.homeassistant.io/migration-uid"]
		evidence = evidence || oldEvidence
	}
	if !evidence {
		return admission.Allowed("configmap is not migration evidence")
	}
	if req.UserInfo.Username != h.OperatorUsername {
		return admission.Denied("migration evidence ConfigMaps are managed only by the operator")
	}
	return admission.Allowed("operator manages migration evidence")
}

func executionHistoryChanged(old, current *hav1alpha1.HomeAssistantMigration) bool {
	return !equalJSON(old.Spec.ExecutionRequests, current.Spec.ExecutionRequests) ||
		!equalJSON(old.Spec.ExecutionAttempts, current.Spec.ExecutionAttempts) ||
		!equalJSON(old.Spec.ExecutionDispatches, current.Spec.ExecutionDispatches) ||
		!equalJSON(old.Spec.Approvals, current.Spec.Approvals) ||
		!equalJSON(old.Spec.RetryOf, current.Spec.RetryOf) ||
		!equalJSON(old.Spec.Verification, current.Spec.Verification) ||
		!equalJSON(old.Spec.Resolutions, current.Spec.Resolutions)
}

func workerMayAppendOnlyDispatch(old, current *hav1alpha1.HomeAssistantMigration) bool {
	if !equalJSON(old.Spec.ExecutionRequests, current.Spec.ExecutionRequests) ||
		!equalJSON(old.Spec.RetryOf, current.Spec.RetryOf) ||
		!equalJSON(old.Spec.ExecutionAttempts, current.Spec.ExecutionAttempts) ||
		!equalJSON(old.Spec.Approvals, current.Spec.Approvals) ||
		!equalJSON(old.Spec.Verification, current.Spec.Verification) ||
		!equalJSON(old.Spec.Resolutions, current.Spec.Resolutions) {
		return false
	}
	if len(current.Spec.ExecutionDispatches) != len(old.Spec.ExecutionDispatches)+1 {
		return false
	}
	for i := range old.Spec.ExecutionDispatches {
		if old.Spec.ExecutionDispatches[i] != current.Spec.ExecutionDispatches[i] {
			return false
		}
	}
	dispatch := current.Spec.ExecutionDispatches[len(old.Spec.ExecutionDispatches)]
	for _, attempt := range old.Spec.ExecutionAttempts {
		if attempt == dispatch {
			return true
		}
	}
	return false
}

func equalJSON(a, b any) bool {
	rawA, errA := json.Marshal(a)
	rawB, errB := json.Marshal(b)
	return errA == nil && errB == nil && string(rawA) == string(rawB)
}

var _ admission.Handler = &MigrationExecutionAdmission{}
