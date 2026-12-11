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
)

// MigrationExecutionAdmission restricts mutation of controller-owned execution
// history. It is an additional identity boundary to the object validator.
type MigrationExecutionAdmission struct {
	OperatorUsername string
	CLIUsernames     map[string]struct{}
	WorkerUsernames  map[string]struct{}
	StageWorkers     map[string]string
	decoder          admission.Decoder
}

func SetupMigrationExecutionAdmissionWithManager(
	mgr ctrl.Manager,
	operatorUsername string,
	cliUsernames []string,
	workerUsernames []string,
	workerBase ...string,
) error {
	if strings.TrimSpace(operatorUsername) == "" {
		return fmt.Errorf("migration execution operator identity unavailable")
	}
	workers := make(map[string]struct{}, len(workerUsernames))
	for _, username := range workerUsernames {
		if username = strings.TrimSpace(username); username != "" {
			workers[username] = struct{}{}
		}
	}
	cli := make(map[string]struct{}, len(cliUsernames))
	for _, username := range cliUsernames {
		if username = strings.TrimSpace(username); username != "" {
			cli[username] = struct{}{}
		}
	}
	if len(workers) == 0 {
		return fmt.Errorf("migration execution worker identities unavailable")
	}
	base := "migration-worker-backup"
	if len(workerBase) > 0 && workerBase[0] != "" {
		base = workerBase[0]
	}
	stages, err := stageWorkerMap(workerUsernames, base)
	if err != nil {
		return err
	}
	handler := &MigrationExecutionAdmission{
		OperatorUsername: operatorUsername,
		CLIUsernames:     cli,
		WorkerUsernames:  workers,
		StageWorkers:     stages,
		decoder:          admission.NewDecoder(mgr.GetScheme()),
	}
	mgr.GetWebhookServer().Register("/validate-migration-execution", &admission.Webhook{Handler: handler})
	return nil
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
	if identityAllowed(h.CLIUsernames, req.UserInfo.Username, req.Namespace) {
		if cliMayAppendOnlyApproval(&old, &current) {
			return admission.Allowed("migration CLI records an approved lifecycle stage")
		}
		return admission.Denied("migration CLI may not mutate controller-owned execution history")
	}
	if req.UserInfo.Username == h.OperatorUsername {
		return admission.Allowed("operator mutates migration execution history")
	}
	if identityAllowed(h.WorkerUsernames, req.UserInfo.Username, req.Namespace) &&
		workerMayAppendOnlyDispatch(&old, &current) &&
		h.workerOwnsNewDispatch(req.UserInfo.Username, req.Namespace, &old, &current) {
		return admission.Allowed("migration worker appends an approved dispatch")
	}
	return admission.Denied("migration execution history may only be mutated by the operator or an approved worker dispatch")
}

// cliMayAppendOnlyApproval permits the public CLI to add exactly one immutable
// human approval while keeping controller-owned execution records untouched.
func cliMayAppendOnlyApproval(old, current *hav1alpha1.HomeAssistantMigration) bool {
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
		!equalJSON(old.Spec.Verification, current.Spec.Verification) ||
		!equalJSON(old.Spec.Resolutions, current.Spec.Resolutions)
}

func workerMayAppendOnlyDispatch(old, current *hav1alpha1.HomeAssistantMigration) bool {
	if !equalJSON(old.Spec.ExecutionRequests, current.Spec.ExecutionRequests) ||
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
