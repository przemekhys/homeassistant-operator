package migration

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	ha "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/haclient"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// BackupScopeDigest identifies a complete, protected observed backup scope.
// It excludes key material and presentation-only fields. The observation must
// be repeated immediately before dispatch; a saved digest alone is not proof
// of current source configuration or recoverability of its key.
func BackupScopeDigest(preflight *BackupPreflight) (string, error) {
	if preflight == nil || preflight.Status != "Ready" || !preflight.Protected ||
		preflight.IncludeDatabase == nil || preflight.IncludeAllAddons == nil || len(preflight.AgentIDs) == 0 {
		return "", fmt.Errorf("backup scope is not verified")
	}
	addons, err := canonicalBackupSelection(preflight.IncludeAddons)
	if err != nil {
		return "", err
	}
	folders, err := canonicalBackupSelection(preflight.IncludeFolders)
	if err != nil {
		return "", err
	}
	agents := append([]string(nil), preflight.AgentIDs...)
	sort.Strings(agents)
	for i, id := range agents {
		if strings.TrimSpace(id) == "" || strings.TrimSpace(id) != id || (i > 0 && id == agents[i-1]) {
			return "", fmt.Errorf("backup destinations are invalid")
		}
	}
	encoded, err := json.Marshal(struct {
		Version          string   `json:"version"`
		IncludeDatabase  bool     `json:"includeDatabase"`
		AgentIDs         []string `json:"agentIDs"`
		Protected        bool     `json:"protected"`
		IncludeAddons    []string `json:"includeAddons"`
		IncludeAllAddons bool     `json:"includeAllAddons"`
		IncludeFolders   []string `json:"includeFolders"`
	}{"v2", *preflight.IncludeDatabase, agents, true, addons, *preflight.IncludeAllAddons, folders})
	if err != nil {
		return "", fmt.Errorf("encode backup scope")
	}
	digest := sha256.Sum256(encoded)
	return "sha256:" + hex.EncodeToString(digest[:]), nil
}

func canonicalBackupSelection(raw json.RawMessage) ([]string, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("backup content selection unavailable")
	}
	var values []string
	if err := json.Unmarshal(raw, &values); err != nil {
		return nil, fmt.Errorf("invalid backup content selection")
	}
	sort.Strings(values)
	for i, value := range values {
		if strings.TrimSpace(value) == "" || strings.TrimSpace(value) != value || (i > 0 && values[i-1] == value) {
			return nil, fmt.Errorf("invalid backup content selection")
		}
	}
	return values, nil
}

type backupPreflightReader interface {
	GetBackupConfig(context.Context, string) (*haclient.BackupConfig, error)
	ListBackupAgents(context.Context, string) ([]haclient.BackupAgent, error)
}

type sourcePreflightReader interface {
	backupPreflightReader
	GetConfig(context.Context, string) (*haclient.ConfigResponse, error)
}

// observeSourceBackupResources verifies the declared source workload and
// endpoint before sending its credential to the source's read-only API.
func observeSourceBackupResources(ctx context.Context, reader client.Reader, op *ha.HomeAssistantMigration, factory func(string) sourcePreflightReader) ha.MigrationPreflightCheck {
	check := ha.MigrationPreflightCheck{ID: "source-backup", Stage: "backup", Result: "Unknown",
		Reason: "SourceBackupObservationUnavailable", Remediation: "verify source identity, access and protected backup settings"}
	if ctx == nil || reader == nil || op == nil || factory == nil || op.Namespace == "" || op.Spec.SourceWorkload == nil ||
		op.Spec.SourceWorkload.Name == "" || op.Spec.SourceWorkload.UID == "" || op.Spec.SourceTokenSecretRef == nil ||
		op.Spec.SourceTokenSecretRef.Name == "" || op.Spec.SourceTokenSecretRef.Key == "" ||
		op.Spec.SourceEndpoint == "" || op.Spec.SourceEndpoint != op.Spec.SourceID {
		return check
	}
	endpoint, err := url.Parse(op.Spec.SourceEndpoint)
	if err != nil || endpoint.Scheme != "https" || endpoint.Host == "" ||
		endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" {
		check.Reason = "SecureSourceTransportRequired"
		check.Remediation = "use a trusted HTTPS source; preserve existing migration evidence before deciding how to proceed"
		return check
	}
	ref := op.Spec.SourceWorkload
	key := client.ObjectKey{Namespace: op.Namespace, Name: ref.Name}
	var object client.Object
	switch ref.Kind {
	case "Deployment":
		object = &appsv1.Deployment{}
	case "StatefulSet":
		object = &appsv1.StatefulSet{}
	default:
		return check
	}
	if err := reader.Get(ctx, key, object); err != nil {
		return check
	}
	if string(object.GetUID()) != ref.UID || !object.GetDeletionTimestamp().IsZero() {
		check.Result, check.Reason = "Fail", "SourceWorkloadIdentityMismatch"
		check.Remediation = "verify the source workload identity and create a new bound migration"
		return check
	}
	check.SubjectUID = string(object.GetUID())
	secret := &corev1.Secret{}
	secretRef := op.Spec.SourceTokenSecretRef
	if err := reader.Get(ctx, client.ObjectKey{Namespace: op.Namespace, Name: secretRef.Name}, secret); err != nil ||
		secret.UID == "" || len(secret.Data[secretRef.Key]) == 0 {
		return check
	}
	observeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	check = observeSourceBackup(observeCtx, factory(op.Spec.SourceEndpoint), string(secret.Data[secretRef.Key]), op.Spec.BackupScopeDigest)
	check.SubjectUID = string(object.GetUID())
	return check
}

// ObserveSourceBackup performs a bounded, read-only observation after verifying
// the source workload and credential binding from Kubernetes.
func ObserveSourceBackup(ctx context.Context, reader client.Reader, op *ha.HomeAssistantMigration) ha.MigrationPreflightCheck {
	return observeSourceBackupResources(ctx, reader, op, func(endpoint string) sourcePreflightReader {
		return haclient.NewMigrationSourceReadClient(endpoint)
	})
}

// observeSourceBackup only confirms the readable protected scope; it never
// infers that the separate backup creation command is registered.
func observeSourceBackup(ctx context.Context, reader sourcePreflightReader, token, approvedDigest string) ha.MigrationPreflightCheck {
	check := ha.MigrationPreflightCheck{
		ID: "source-backup", Stage: "backup", Result: "Unknown", Reason: "SourceBackupObservationUnavailable",
		Remediation: "verify source access and protected backup settings, then rerun preflight",
	}
	if reader == nil || strings.TrimSpace(token) == "" || strings.TrimSpace(approvedDigest) == "" {
		return check
	}
	config, err := reader.GetConfig(ctx, token)
	if err != nil || config == nil || CheckVersionDirection(config.Version, config.Version) != nil {
		check.Reason = "SourceVersionUncomparableOrUnavailable"
		return check
	}
	observation := observeBackupPreflight(ctx, reader, token)
	digest, err := BackupScopeDigest(observation)
	if err != nil {
		return check
	}
	if digest != approvedDigest {
		check.Result, check.Reason = "Fail", "SourceBackupScopeChanged"
		check.Remediation = "review the changed source backup settings and obtain a new approval"
		return check
	}
	check.Result, check.Reason, check.Remediation = "Pass", "ProtectedBackupScopeObserved", ""
	return check
}

type recoveryKeyCheckingReader struct {
	backupPreflightReader
	key     []byte
	matched bool
}

func (r *recoveryKeyCheckingReader) GetBackupConfig(ctx context.Context, token string) (*haclient.BackupConfig, error) {
	config, err := r.backupPreflightReader.GetBackupConfig(ctx, token)
	if err == nil && config != nil && config.CreateBackup.Password != nil {
		r.matched = subtle.ConstantTimeCompare([]byte(*config.CreateBackup.Password), r.key) == 1
	}
	return config, err
}

// VerifyBackupScopeAndKey compares the separately supplied recovery key with
// the currently observed native backup settings as well as checking the scope.
// Matching settings are not proof that an already-created archive can restore.
func VerifyBackupScopeAndKey(ctx context.Context, reader backupPreflightReader, token, approvedDigest string, key []byte) error {
	if reader == nil || len(key) == 0 {
		return fmt.Errorf("backup recovery key is unavailable")
	}
	checking := &recoveryKeyCheckingReader{backupPreflightReader: reader, key: key}
	if err := VerifyBackupScope(ctx, checking, token, approvedDigest); err != nil {
		return err
	}
	// Re-read settings after agent discovery; never rely solely on the earlier
	// password comparison if the source changed during that observation.
	checking.matched = false
	config, err := checking.GetBackupConfig(ctx, token)
	if err != nil || config == nil {
		return fmt.Errorf("current backup settings unavailable")
	}
	if !checking.matched {
		return fmt.Errorf("backup recovery key does not match current source settings")
	}
	latest := &BackupPreflight{Status: "Ready", Protected: backupAgentsProtected(config),
		IncludeDatabase: config.CreateBackup.IncludeDatabase, AgentIDs: config.CreateBackup.AgentIDs,
		IncludeAddons: config.CreateBackup.IncludeAddons, IncludeAllAddons: config.CreateBackup.IncludeAllAddons,
		IncludeFolders: config.CreateBackup.IncludeFolders}
	digest, err := BackupScopeDigest(latest)
	if err != nil || digest != approvedDigest {
		return fmt.Errorf("current backup scope differs from the approved scope")
	}
	return nil
}

func backupAgentsProtected(config *haclient.BackupConfig) bool {
	if config == nil || config.CreateBackup.Password == nil || *config.CreateBackup.Password == "" || len(config.CreateBackup.AgentIDs) == 0 {
		return false
	}
	for _, id := range config.CreateBackup.AgentIDs {
		agent, exists := config.Agents[id]
		if !exists || agent.Protected == nil || !*agent.Protected {
			return false
		}
	}
	return true
}

// VerifyBackupScope re-observes HA and compares the current protected scope
// with the approved digest. It does not send a backup request and does not
// establish that the operator has the recovery key.
func VerifyBackupScope(ctx context.Context, reader backupPreflightReader, token, approvedDigest string) error {
	if reader == nil || strings.TrimSpace(token) == "" || strings.TrimSpace(approvedDigest) == "" {
		return fmt.Errorf("backup scope verification requires source access and an approved digest")
	}
	current := observeBackupPreflight(ctx, reader, token)
	digest, err := BackupScopeDigest(current)
	if err != nil {
		return fmt.Errorf("current backup scope is unavailable or unprotected")
	}
	if digest != approvedDigest {
		return fmt.Errorf("current backup scope differs from the approved scope")
	}
	return nil
}

// observeBackupPreflight is read-only. It deliberately projects no password,
// remote error text, or raw backup configuration into the public report.
func observeBackupPreflight(ctx context.Context, reader backupPreflightReader, token string) *BackupPreflight {
	result := &BackupPreflight{Status: "Blocked", Limitations: []string{
		"external databases and additional volumes require separate migration",
		"archive recovery key must be retained independently",
	}, CommandAvailability: "Unknown"}
	config, err := reader.GetBackupConfig(ctx, token)
	if err != nil || config == nil {
		result.Reason = "backup configuration unavailable"
		return result
	}
	if config.CreateBackup.IncludeDatabase != nil {
		include := *config.CreateBackup.IncludeDatabase
		result.IncludeDatabase = &include
	}
	result.Protected = backupAgentsProtected(config)
	result.IncludeAddons = append(json.RawMessage(nil), config.CreateBackup.IncludeAddons...)
	result.IncludeFolders = append(json.RawMessage(nil), config.CreateBackup.IncludeFolders...)
	if config.CreateBackup.IncludeAllAddons != nil {
		include := *config.CreateBackup.IncludeAllAddons
		result.IncludeAllAddons = &include
	}
	result.AgentIDs = append([]string(nil), config.CreateBackup.AgentIDs...)
	sort.Strings(result.AgentIDs)
	if result.IncludeDatabase == nil || len(result.AgentIDs) == 0 {
		result.Reason = "backup scope or destination is incomplete"
		return result
	}
	for i, id := range result.AgentIDs {
		if strings.TrimSpace(id) == "" || strings.TrimSpace(id) != id || (i > 0 && id == result.AgentIDs[i-1]) {
			result.Reason = "backup destination is incomplete or ambiguous"
			return result
		}
	}
	if !result.Protected {
		result.Reason = "protected backup key unavailable"
		return result
	}
	agents, err := reader.ListBackupAgents(ctx, token)
	if err != nil {
		result.Reason = "backup destination observation unavailable"
		return result
	}
	available := make(map[string]int, len(agents))
	for _, agent := range agents {
		available[agent.ID]++
	}
	for _, id := range result.AgentIDs {
		if available[id] != 1 {
			result.Reason = "backup destination unavailable or ambiguous"
			return result
		}
	}
	result.Status = "Ready"
	if _, err := BackupScopeDigest(result); err != nil {
		result.Status = "Blocked"
		result.Reason = "backup content selection unavailable or invalid"
	}
	return result
}
