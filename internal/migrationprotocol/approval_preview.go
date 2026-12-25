package migrationprotocol

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"

	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
)

// ApprovalPreview is a non-secret, local review document bound to one
// authoritative operation version.
type ApprovalPreview struct {
	SchemaVersion       string `json:"schemaVersion"`
	OperationUID        string `json:"operationUID"`
	ResourceVersion     string `json:"resourceVersion"`
	ApprovalID          string `json:"approvalID"`
	TargetUID           string `json:"targetUID"`
	SourceUID           string `json:"sourceUID,omitempty"`
	SourceID            string `json:"sourceID,omitempty"`
	ArchiveDigest       string `json:"archiveDigest,omitempty"`
	ScopeDigest         string `json:"scopeDigest,omitempty"`
	VerificationDigest  string `json:"verificationDigest,omitempty"`
	ResultDigest        string `json:"resultDigest,omitempty"`
	BackupCommandNotice string `json:"backupCommandNotice,omitempty"`
	ReviewID            string `json:"reviewID"`
}

func NewApprovalPreview(op *hav1alpha1.HomeAssistantMigration, approvalID string) (ApprovalPreview, error) {
	if op == nil || !SupportedApprovalID(approvalID) || op.UID == "" || op.ResourceVersion == "" || op.Spec.Target.UID == "" {
		return ApprovalPreview{}, fmt.Errorf("approval preview requires authoritative operation bindings")
	}
	verification, err := VerificationDigest(op.Spec.Verification)
	if err != nil {
		return ApprovalPreview{}, fmt.Errorf("approval preview verification binding: %w", err)
	}
	p := ApprovalPreview{
		SchemaVersion: "migration-approval-preview/v1", OperationUID: string(op.UID),
		ResourceVersion: op.ResourceVersion, ApprovalID: approvalID, TargetUID: op.Spec.Target.UID,
		VerificationDigest: verification,
	}
	if op.Spec.SourceWorkload != nil {
		p.SourceUID = op.Spec.SourceWorkload.UID
	}
	if op.Spec.Archive != nil {
		p.ArchiveDigest = op.Spec.Archive.Digest
	}
	switch approvalID {
	case "backup-settings-stable", "backup":
		p.ScopeDigest = op.Spec.BackupScopeDigest
		if op.Spec.SourceWorkload == nil {
			source := op.Spec.SourceID
			u, err := url.Parse(source)
			if err != nil || source == "" || strings.TrimSpace(source) != source ||
				source != op.Spec.SourceEndpoint || (u.Scheme != "http" && u.Scheme != "https") ||
				u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
				return ApprovalPreview{}, fmt.Errorf("backup approval requires a valid external source identity")
			}
			p.SourceID = source
		}
		if approvalID == "backup" {
			p.BackupCommandNotice = "Backup command availability is unconfirmed; only one dispatch will be attempted."
		}
	case "restore":
		p.ScopeDigest = op.Spec.RestoreScopeDigest
	case "resume", "manual-cutover":
		if op.Status.Execution != nil && op.Status.Execution.Verification != nil {
			p.ResultDigest = op.Status.Execution.Verification.ResultDigest
		}
	}
	if err := validateApprovalBindings(p); err != nil {
		return ApprovalPreview{}, err
	}
	// ResourceVersion fences a saved preview at apply time. It is intentionally
	// not part of the durable approval identity because recording an approval
	// changes it and must not make a repeated --confirm duplicate the record.
	identity := p.SchemaVersion + "\x00" + p.OperationUID + "\x00" + p.ApprovalID + "\x00" +
		p.TargetUID + "\x00" + p.SourceUID + "\x00" + p.ArchiveDigest + "\x00" + p.ScopeDigest + "\x00" +
		p.VerificationDigest + "\x00" + p.ResultDigest
	if p.SourceID != "" {
		identity += "\x00" + p.SourceID
	}
	sum := sha256.Sum256([]byte(identity))
	p.ReviewID = "sha256:" + hex.EncodeToString(sum[:])
	return p, nil
}

func validateApprovalBindings(p ApprovalPreview) error {
	switch p.ApprovalID {
	case "backup-settings-stable", "backup":
		if (p.SourceUID == "" && p.SourceID == "") || p.ScopeDigest == "" {
			return fmt.Errorf("%s approval requires source and backup scope bindings", p.ApprovalID)
		}
	case "source-stop":
		if p.SourceUID == "" {
			return fmt.Errorf("source-stop approval requires source workload binding")
		}
	case "restore":
		if p.SourceUID == "" || p.ArchiveDigest == "" || p.ScopeDigest == "" {
			return fmt.Errorf("restore approval requires source, archive, and restore scope bindings")
		}
	case "resume", "manual-cutover":
		if p.ArchiveDigest == "" || p.ResultDigest == "" {
			return fmt.Errorf("%s approval requires archive and verification result bindings", p.ApprovalID)
		}
	}
	return nil
}

// SupportedApprovalID limits approval requests to explicit, reviewed stages.
func SupportedApprovalID(id string) bool {
	switch id {
	case "backup-settings-stable", "backup", "source-stop", "restore", "resume", "manual-cutover":
		return true
	default:
		return false
	}
}
