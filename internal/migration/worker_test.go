package migration

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	ha "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/haclient"
	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

type loseWorkerDispatchResponse struct {
	client.Client
	lost bool
}

type verifyingDispatchSource struct {
	*dispatchSource
	projections     map[string][]byte
	profileFailures int
	profileVersion  string
}

type revokeApprovalSource struct {
	*verifyingDispatchSource
	kube          client.Client
	key           client.ObjectKey
	replaceSource bool
}

type rotateKeySource struct {
	*verifyingDispatchSource
	kube       client.Client
	secretName string
}

func (s *rotateKeySource) GetBackupConfig(ctx context.Context, token string) (*haclient.BackupConfig, error) {
	key := &corev1.Secret{}
	if err := s.kube.Get(ctx, client.ObjectKey{Namespace: "default", Name: s.secretName}, key); err != nil {
		return nil, err
	}
	key.Data[s.secretName] = []byte("rotated")
	if err := s.kube.Update(ctx, key); err != nil {
		return nil, err
	}
	return s.verifyingDispatchSource.GetBackupConfig(ctx, token)
}

func (s *revokeApprovalSource) GetBackupConfig(ctx context.Context, token string) (*haclient.BackupConfig, error) {
	op := &ha.HomeAssistantMigration{}
	if err := s.kube.Get(ctx, s.key, op); err != nil {
		return nil, err
	}
	if s.replaceSource {
		op.Spec.SourceWorkload.UID = "replacement"
	} else {
		for i := range op.Spec.Approvals {
			if op.Spec.Approvals[i].ID == "backup" {
				op.Spec.Approvals[i].Approved = false
			}
		}
	}
	if err := s.kube.Update(ctx, op); err != nil {
		return nil, err
	}
	return s.verifyingDispatchSource.GetBackupConfig(ctx, token)
}

type nilProfileSource struct{}

func (nilProfileSource) GetConfigProfile(context.Context, string) (*haclient.ConfigProfile, error) {
	return nil, nil
}

func TestWorkerProfileRejectsNilConfig(t *testing.T) {
	if err := observeWorkerProfile(context.Background(), nilProfileSource{}, "private-token"); err == nil {
		t.Fatal("missing source configuration accepted")
	}
}

func (s *verifyingDispatchSource) GetConfigProfile(context.Context, string) (*haclient.ConfigProfile, error) {
	if s.profileFailures > 0 {
		s.profileFailures--
		return nil, &haclient.Error{Type: haclient.ErrorTypeNotReady}
	}
	version := s.profileVersion
	if version == "" {
		version = "2026.11.0"
	}
	return &haclient.ConfigProfile{Version: version}, nil
}

func TestWorkerProfileRetriesOnlyReadObservation(t *testing.T) {
	source := &verifyingDispatchSource{dispatchSource: &dispatchSource{}, profileFailures: 1}
	if err := observeWorkerProfile(context.Background(), source, "private-token"); err != nil {
		t.Fatal(err)
	}
	if source.calls != 0 {
		t.Fatal("profile observation sent a mutation")
	}
	source.profileVersion = "2027.1.0"
	if err := observeWorkerProfile(context.Background(), source, "private-token"); err != nil || source.calls != 0 {
		t.Fatal("unlisted stable source rejected solely by version")
	}
	source.profileVersion = "2027.1.0-rc.1"
	if err := observeWorkerProfile(context.Background(), source, "private-token"); err == nil || source.calls != 0 {
		t.Fatal("uncomparable source version accepted")
	}
}

func (s *verifyingDispatchSource) ReadMigrationVerification(_ context.Context, _ string, kind, id string) ([]byte, error) {
	value, ok := s.projections[kind+"/"+id]
	if !ok {
		return nil, errors.New("unavailable")
	}
	return value, nil
}

type verifyingConcurrentSource struct {
	*concurrentDispatchSource
	projections map[string][]byte
}

func (s *verifyingConcurrentSource) GetConfigProfile(context.Context, string) (*haclient.ConfigProfile, error) {
	return &haclient.ConfigProfile{Version: "2026.11.0"}, nil
}

func (s *verifyingConcurrentSource) ReadMigrationVerification(_ context.Context, _ string, kind, id string) ([]byte, error) {
	value, ok := s.projections[kind+"/"+id]
	if !ok {
		return nil, errors.New("unavailable")
	}
	return value, nil
}

func (c *loseWorkerDispatchResponse) Update(ctx context.Context, obj client.Object, opts ...client.UpdateOption) error {
	if err := c.Client.Update(ctx, obj, opts...); err != nil {
		return err
	}
	if _, ok := obj.(*ha.HomeAssistantMigration); ok && !c.lost {
		c.lost = true
		return errors.New("lost response")
	}
	return nil
}

func TestWorkerRejectsUnacceptedOrUnattemptedRequest(t *testing.T) {
	s := runtime.NewScheme()
	if err := ha.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	if err := corev1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	op := &ha.HomeAssistantMigration{ObjectMeta: metav1.ObjectMeta{Name: "operation", Namespace: "default", UID: "uid"}, Spec: ha.HomeAssistantMigrationSpec{ExecutionProtocol: "v1"}}
	kube := fake.NewClientBuilder().WithScheme(s).WithObjects(op).Build()
	if _, err := ReadWorkerRequest(context.Background(), kube, "default", "operation", "backup", "sha256:"+strings.Repeat("a", 64)); err == nil {
		t.Fatal("accepted unbound request")
	}
}

func TestBackupWorkerClaimsOnceAndPinsSecrets(t *testing.T) {
	ctx := context.Background()
	s := runtime.NewScheme()
	if err := ha.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	if err := corev1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	if err := hav1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	include := true
	password := "recovery-password"
	projection := []byte(`{"entityId":"todo.test","items":[{"uid":"1","summary":"test","status":"needs_action"}]}`)
	source := &verifyingDispatchSource{dispatchSource: &dispatchSource{backupReader: backupReader{config: &haclient.BackupConfig{CreateBackup: haclient.BackupCreateConfig{IncludeDatabase: &include, AgentIDs: []string{"backup.local"}, Password: &password}}, agents: []haclient.BackupAgent{{ID: "backup.local"}}}, id: "job-id"}, projections: map[string][]byte{"TodoItems/todo.test": projection}}
	scope, err := BackupScopeDigest(observeBackupPreflight(ctx, source, "private-token"))
	if err != nil {
		t.Fatal(err)
	}
	itemDigest, err := migrationprotocol.ProjectionDigest("TodoItems", "todo.test", projection)
	if err != nil {
		t.Fatal(err)
	}
	items := []ha.MigrationVerificationItem{{Kind: "TodoItems", ID: "todo.test", ExpectedDigest: itemDigest}}
	vd, err := migrationprotocol.VerificationDigest(items)
	if err != nil {
		t.Fatal(err)
	}
	token := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "token", Namespace: "default", UID: "token-uid", ResourceVersion: "1"}, Data: map[string][]byte{"token": []byte("private-token")}}
	key := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "key", Namespace: "default", UID: "key-uid", ResourceVersion: "1"}, Data: map[string][]byte{"key": []byte(password)}}
	r := ha.MigrationExecutionRequest{Version: "v1", Stage: "backup", OperationUID: "uid", SourceID: "https://source.example", SourceEndpoint: "https://source.example", ReportID: "report", Target: ha.MigrationTarget{Name: "target", UID: "target-uid"}, ScopeDigest: scope, VerificationDigest: vd, BackupCommandAcknowledged: true, ArchiveStorage: &ha.MigrationArchiveStorage{PVCName: "archive", DescriptorName: "descriptor"}, SourceToken: &ha.MigrationSecretIdentity{Name: "token", Key: "token", UID: "token-uid", ResourceVersion: "1"}, RecoveryKey: &ha.MigrationSecretIdentity{Name: "key", Key: "key", UID: "key-uid", ResourceVersion: "1"}}
	r.RequestID, err = migrationprotocol.RequestID(r)
	if err != nil {
		t.Fatal(err)
	}
	op := &ha.HomeAssistantMigration{ObjectMeta: metav1.ObjectMeta{Name: "operation", Namespace: "default", UID: "uid"}, Spec: ha.HomeAssistantMigrationSpec{ExecutionProtocol: "v1", SourceID: r.SourceID, SourceEndpoint: r.SourceEndpoint, ReportID: r.ReportID, Target: r.Target, BackupScopeDigest: r.ScopeDigest, SourceTokenSecretRef: &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: "token"}, Key: "token"}, RecoveryKeySecretRef: &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: "key"}, Key: "key"}, ArchiveStorage: r.ArchiveStorage, Verification: items, Approvals: []ha.MigrationApproval{{ID: "backup", Approved: true, Digest: r.ReportID, ScopeDigest: r.ScopeDigest, TargetUID: r.Target.UID, VerificationDigest: r.VerificationDigest, BackupCommandAcknowledged: true}, {ID: "backup-settings-stable", Approved: true, Digest: r.ReportID, ScopeDigest: r.ScopeDigest, TargetUID: r.Target.UID}}, ExecutionRequests: []ha.MigrationExecutionRequest{r}, ExecutionAttempts: []ha.MigrationExecutionAttempt{{Stage: "backup", RequestID: r.RequestID}}}}
	op.Spec.SourceWorkload = &ha.MigrationSourceWorkload{Kind: "Deployment", Name: "source", UID: "source-uid"}
	for i := range op.Spec.Approvals {
		op.Spec.Approvals[i].SourceUID = "source-uid"
		op.Spec.Approvals[i].OperationUID = string(op.UID)
	}
	for _, change := range []string{"agent", "scope", "key", "missing-config", "backup-approval", "missing-retry-origin", "late-revocation", "late-source-replacement", "late-key-rotation", "late-token-rotation"} {
		t.Run("changed "+change+" stops before POST", func(t *testing.T) {
			changedInclude := include
			changedPassword := password
			changedKey := key.DeepCopy()
			changedOp := op.DeepCopy()
			changedConfig := &haclient.BackupConfig{CreateBackup: haclient.BackupCreateConfig{
				IncludeDatabase: &changedInclude, AgentIDs: []string{"backup.local"}, Password: &changedPassword,
			}}
			agents := []haclient.BackupAgent{{ID: "backup.local"}}
			switch change {
			case "agent":
				changedConfig.CreateBackup.AgentIDs = []string{"backup.other"}
				agents = []haclient.BackupAgent{{ID: "backup.other"}}
			case "scope":
				changedInclude = false
			case "key":
				changedKey.Data["key"] = []byte("different-key")
			case "missing-config":
				changedConfig = nil
			case "backup-approval":
				changedOp.Spec.Approvals[0].Approved = false
			case "missing-retry-origin":
				changedOp.Spec.RetryOf = &ha.MigrationRetryOrigin{Name: "original", UID: "original-uid", RequestID: r.RequestID}
				changedOp.Spec.Approvals = append(changedOp.Spec.Approvals, ha.MigrationApproval{
					ID: "retry-risk", Approved: true, OperationUID: string(changedOp.UID), Digest: r.RequestID,
					SourceUID: changedOp.Spec.SourceWorkload.UID, TargetUID: r.Target.UID, ScopeDigest: r.ScopeDigest, VerificationDigest: r.VerificationDigest,
				})
			}
			changedSource := &verifyingDispatchSource{dispatchSource: &dispatchSource{
				backupReader: backupReader{config: changedConfig, agents: agents}, id: "job-id",
			}, projections: source.projections}
			changedKube := fake.NewClientBuilder().WithScheme(s).WithObjects(changedOp, token.DeepCopy(), changedKey).Build()
			var source BackupWorkerSource = changedSource
			if change == "late-revocation" {
				source = &revokeApprovalSource{verifyingDispatchSource: changedSource, kube: changedKube, key: client.ObjectKeyFromObject(changedOp)}
			}
			if change == "late-source-replacement" {
				source = &revokeApprovalSource{verifyingDispatchSource: changedSource, kube: changedKube, key: client.ObjectKeyFromObject(changedOp), replaceSource: true}
			}
			if change == "late-key-rotation" {
				source = &rotateKeySource{verifyingDispatchSource: changedSource, kube: changedKube, secretName: "key"}
			}
			if change == "late-token-rotation" {
				source = &rotateKeySource{verifyingDispatchSource: changedSource, kube: changedKube, secretName: "token"}
			}
			err := RunBackupWorker(ctx, changedKube, s, "default", "operation", r.RequestID, source)
			if err == nil || changedSource.calls != 0 {
				t.Fatalf("changed %s did not block dispatch: calls=%d err=%v", change, changedSource.calls, err)
			}
			if strings.Contains(err.Error(), password) || strings.Contains(err.Error(), "private-token") {
				t.Fatal("worker error leaked credential")
			}
			current := &ha.HomeAssistantMigration{}
			if err := changedKube.Get(ctx, client.ObjectKeyFromObject(op), current); err != nil {
				t.Fatal(err)
			}
			if len(current.Spec.ExecutionDispatches) != 0 {
				t.Fatal("failed preflight spent the dispatch marker")
			}
		})
	}
	kube := fake.NewClientBuilder().WithScheme(s).WithObjects(op, token, key).Build()
	if err := RunBackupWorker(ctx, kube, s, "default", "operation", r.RequestID, source); err != nil {
		t.Fatal(err)
	}
	if source.calls != 1 {
		t.Fatalf("sent %d times", source.calls)
	}
	if err := RunBackupWorker(ctx, kube, s, "default", "operation", r.RequestID, source); err == nil || source.calls != 1 {
		t.Fatal("repeat dispatch accepted")
	}
	current := &ha.HomeAssistantMigration{}
	if err := kube.Get(ctx, client.ObjectKeyFromObject(op), current); err != nil {
		t.Fatal(err)
	}
	aborted := current.DeepCopy()
	aborted.Spec.Resolutions = []ha.MigrationResolution{{Version: "v1", Stage: "backup", RequestID: r.RequestID, Decision: "Abort"}}
	abortKube := fake.NewClientBuilder().WithScheme(s).WithObjects(aborted, token.DeepCopy(), key.DeepCopy()).Build()
	if _, err := ReadWorkerRequest(ctx, abortKube, "default", "operation", "backup", r.RequestID); err == nil {
		t.Fatal("aborted worker request accepted")
	}
	if err := RunBackupWorker(ctx, abortKube, s, "default", "operation", r.RequestID, source); err == nil || source.calls != 1 {
		t.Fatal("abort authorised another dispatch")
	}
	cm := &corev1.ConfigMap{}
	name := "migration-receipt-" + strings.TrimPrefix(r.RequestID, "sha256:")[:40]
	if err := kube.Get(ctx, client.ObjectKey{Namespace: "default", Name: name}, cm); err != nil {
		t.Fatal(err)
	}
	var acceptedReceipt BackupDispatchReceipt
	if err := json.Unmarshal([]byte(cm.Data[backupDispatchReceiptKey]), &acceptedReceipt); err != nil ||
		acceptedReceipt.SourceVersion != "2026.11.0" {
		t.Fatalf("dispatch receipt lacks independently observed source version: %#v %v", acceptedReceipt, err)
	}
	if owner := metav1.GetControllerOf(cm); owner == nil || owner.UID != op.UID {
		t.Fatal("receipt not owned by migration")
	}
	ownerTrue := true
	pvc := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: "archive", Namespace: "default", UID: "pvc-uid", OwnerReferences: []metav1.OwnerReference{{APIVersion: ha.GroupVersion.String(), Kind: "HomeAssistantMigration", Name: op.Name, UID: op.UID, Controller: &ownerTrue}}}}
	if err := kube.Create(ctx, pvc); err != nil {
		t.Fatal(err)
	}
	metadata := map[string]any{"slug": "job-id", "version": 2, "type": "partial", "compressed": true, "protected": true, "date": "2026-11-15T22:18:00Z", "name": "test", "homeassistant": map[string]any{"version": "2026.11.0", "exclude_database": false}, "extra": map[string]any{"instance_id": "disposable", "with_automatic_settings": true}}
	archiveBytes := string(profileFixture(t, []byte(password), payloadFixture(t, tar.Header{Name: "data", Mode: 0600, Size: 32}), metadata))
	observer := &backupObservationFixture{backupReader: source.backupReader, details: &haclient.BackupDetails{AgentErrors: map[string]any{}, Backup: haclient.BackupArchive{ID: "job-id", Date: "2026-11-15T22:18:00Z", HomeAssistantVersion: "2026.11.0", Automatic: true, DatabaseIncluded: &include, HomeAssistantIncluded: &include, Folders: []string{}, Addons: []json.RawMessage{}, FailedFolders: []string{}, FailedAddons: []json.RawMessage{}, FailedAgentIDs: []string{}, Agents: map[string]haclient.BackupAgentCopy{"backup.local": {Protected: true, Size: int64(len(archiveBytes))}}}}, keyOK: true, archive: archiveBytes}
	t.Run("lost receipt and indicated ID remain unknown", func(t *testing.T) {
		current := &ha.HomeAssistantMigration{}
		if err := kube.Get(ctx, client.ObjectKeyFromObject(op), current); err != nil {
			t.Fatal(err)
		}
		e := migrationprotocol.Evidence{Version: "v1", OperationUID: string(op.UID), RequestID: r.RequestID, Stage: "backup", SourceID: r.SourceID, TargetUID: r.Target.UID, JobID: "job-id", BackupID: "job-id"}
		b, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		yes := true
		hint := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "resolution", Namespace: op.Namespace, UID: "hint-uid"}, Immutable: &yes, Data: map[string]string{"evidence.json": string(b)}}
		current.Spec.Resolutions = []ha.MigrationResolution{{Version: "v1", Stage: "backup", RequestID: r.RequestID, Decision: "ObserveExternalResult", EvidenceRef: &ha.MigrationEvidenceReference{APIVersion: "v1", Kind: "ConfigMap", Name: hint.Name, UID: string(hint.UID), Key: "evidence.json"}}}
		lost := fake.NewClientBuilder().WithScheme(s).WithObjects(current, token.DeepCopy(), key.DeepCopy(), pvc.DeepCopy(), hint).Build()
		dir := t.TempDir()
		if err := ArchiveDispatchedBackup(ctx, descriptorUIDClient{lost}, observer, "default", "operation", r.RequestID, dir, time.Millisecond); err == nil {
			t.Fatal("hint without durable accepted receipt authorized archive processing")
		}
		if _, _, err := ReadValidatedBackupEvidence(ctx, lost, current, r); err == nil {
			t.Fatal("hint was promoted to provenance")
		}
		if err := RunBackupWorker(ctx, lost, s, "default", "operation", r.RequestID, source); err == nil || source.calls != 1 {
			t.Fatal("resolution reopened dispatch")
		}
		receipt := &corev1.ConfigMap{}
		if err := lost.Get(ctx, client.ObjectKey{Namespace: op.Namespace, Name: name}, receipt); err == nil {
			t.Fatal("missing dispatch receipt was recreated")
		}
		// The hint's Kubernetes UID is part of the durable binding.
		wrong := current.DeepCopy()
		wrong.Spec.Resolutions[0].EvidenceRef.UID = "different"
		if err := lost.Update(ctx, wrong); err != nil {
			t.Fatal(err)
		}
		if _, _, err := ReadValidatedBackupEvidence(ctx, lost, wrong, r); err == nil {
			t.Fatal("foreign resolution evidence accepted after restart")
		}
	})
	t.Run("dispatching receipt remains unchanged", func(t *testing.T) {
		current := &ha.HomeAssistantMigration{}
		if err := kube.Get(ctx, client.ObjectKeyFromObject(op), current); err != nil {
			t.Fatal(err)
		}
		e := migrationprotocol.Evidence{Version: "v1", OperationUID: string(op.UID), RequestID: r.RequestID, Stage: r.Stage, SourceID: r.SourceID, TargetUID: r.Target.UID, JobID: "job-id"}
		b, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		yes := true
		hint := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "hint", Namespace: op.Namespace, UID: "hint-uid"}, Immutable: &yes, Data: map[string]string{"result": string(b)}}
		current.Spec.Resolutions = []ha.MigrationResolution{{Version: "v1", Stage: r.Stage, RequestID: r.RequestID, Decision: "ObserveExternalResult", EvidenceRef: &ha.MigrationEvidenceReference{APIVersion: "v1", Kind: "ConfigMap", Name: hint.Name, UID: string(hint.UID), Key: "result"}}}
		dispatch := BackupDispatchReceipt{RequestID: r.RequestID, OperationUID: r.OperationUID, TargetUID: r.Target.UID, ReportID: r.ReportID, ScopeDigest: r.ScopeDigest, Phase: "Dispatching"}
		body, err := json.Marshal(dispatch)
		if err != nil {
			t.Fatal(err)
		}
		receipt := cm.DeepCopy()
		receipt.ResourceVersion = ""
		receipt.Data[backupDispatchReceiptKey] = string(body)
		clone := fake.NewClientBuilder().WithScheme(s).WithObjects(current, token.DeepCopy(), key.DeepCopy(), pvc.DeepCopy(), hint, receipt).Build()
		if err := ArchiveDispatchedBackup(ctx, descriptorUIDClient{clone}, observer, "default", "operation", r.RequestID, t.TempDir(), time.Millisecond); err == nil {
			t.Fatal("dispatching receipt and hint authorized archive processing")
		}
		stored := &corev1.ConfigMap{}
		if err := clone.Get(ctx, client.ObjectKeyFromObject(receipt), stored); err != nil {
			t.Fatal(err)
		}
		if stored.Data[backupDispatchReceiptKey] != string(body) || source.calls != 1 {
			t.Fatal("resolution changed receipt or dispatched again")
		}
	})
	dir := t.TempDir()
	if err := ArchiveDispatchedBackup(ctx, descriptorUIDClient{kube}, observer, "default", "operation", r.RequestID, dir, time.Millisecond); err != nil {
		t.Fatalf("archive not verified: %v", err)
	}
	if err := kube.Get(ctx, client.ObjectKeyFromObject(op), op); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ReadValidatedBackupEvidence(ctx, kube, op, r); err != nil {
		t.Fatal(err)
	}
	t.Run("preflight reads bound archive evidence", func(t *testing.T) {
		descriptor, cm, err := ReadValidatedBackupEvidence(ctx, kube, op, r)
		if err != nil {
			t.Fatal(err)
		}
		upload := ha.MigrationExecutionRequest{
			Version: "v1", Stage: "upload", OperationUID: r.OperationUID, SourceID: r.SourceID,
			ReportID: r.ReportID, Target: r.Target, ScopeDigest: r.ScopeDigest, VerificationDigest: r.VerificationDigest,
			ArchiveRef:    &ha.MigrationObjectReference{Name: cm.Name, UID: string(cm.UID)},
			ArchiveDigest: descriptor.Digest, ArchivePVCUID: descriptor.PVCUID,
		}
		upload.RequestID, err = migrationprotocol.RequestID(upload)
		if err != nil {
			t.Fatal(err)
		}
		for _, stage := range []string{"upload", "restore"} {
			t.Run(stage, func(t *testing.T) {
				current := op.DeepCopy()
				current.Spec.ExecutionRequests = append(current.Spec.ExecutionRequests, upload)
				if stage == "restore" {
					restore := upload
					restore.Stage, restore.UploadRequestID, restore.RecoveryKey = "restore", upload.RequestID, r.RecoveryKey
					restore.RequestID, err = migrationprotocol.RequestID(restore)
					if err != nil {
						t.Fatal(err)
					}
					current.Spec.ExecutionRequests = append(current.Spec.ExecutionRequests, restore)
				}
				if check := archiveProfileCheck(ctx, kube, current); check.Result != "Pass" {
					t.Fatalf("bound archive not verified: %#v", check)
				}
				last := &current.Spec.ExecutionRequests[len(current.Spec.ExecutionRequests)-1]
				last.ArchiveDigest = "sha256:" + strings.Repeat("f", 64)
				last.RequestID, err = migrationprotocol.RequestID(*last)
				if err != nil {
					t.Fatal(err)
				}
				if check := archiveProfileCheck(ctx, kube, current); check.Result == "Pass" {
					t.Fatal("foreign archive evidence accepted")
				}
			})
		}
	})
	if version, err := ReadValidatedSourceVersion(ctx, kube, op); err != nil || version != "2026.11.0" {
		t.Fatalf("bound source version = %q: %v", version, err)
	}
	t.Run("source version mismatch or absence blocks restore evidence", func(t *testing.T) {
		for _, version := range []string{"", "2026.12.2"} {
			receipt := cm.DeepCopy()
			changed := acceptedReceipt
			changed.SourceVersion = version
			body, err := json.Marshal(changed)
			if err != nil {
				t.Fatal(err)
			}
			receipt.Data[backupDispatchReceiptKey] = string(body)
			objects := make([]client.Object, 0, 7)
			objects = append(objects, op.DeepCopy(), token.DeepCopy(), key.DeepCopy(), pvc.DeepCopy(), receipt)
			for _, name := range []string{"descriptor", sourceEvidenceName(r.RequestID)} {
				evidence := &corev1.ConfigMap{}
				if err := kube.Get(ctx, client.ObjectKey{Namespace: op.Namespace, Name: name}, evidence); err != nil {
					t.Fatal(err)
				}
				objects = append(objects, evidence)
			}
			clone := fake.NewClientBuilder().WithScheme(s).WithObjects(objects...).Build()
			if _, _, err := ReadValidatedBackupEvidence(ctx, clone, op, r); err == nil {
				t.Fatalf("receipt source version %q accepted", version)
			}
			if err := ArchiveDispatchedBackup(ctx, descriptorUIDClient{clone}, observer, "default", "operation", r.RequestID, dir, time.Millisecond); err == nil {
				t.Fatalf("missing or foreign source version %q permitted revalidation", version)
			}
		}
	})
	descriptor := &corev1.ConfigMap{}
	if err := kube.Get(ctx, client.ObjectKey{Namespace: op.Namespace, Name: "descriptor"}, descriptor); err != nil {
		t.Fatal(err)
	}
	var published ArchiveDescriptor
	if err := migrationprotocol.Decode([]byte(descriptor.Data["descriptor.json"]), &published); err != nil {
		t.Fatal(err)
	}
	if published.Validation == nil || published.Validation.Profile != detectedArchiveProfile {
		t.Fatalf("new descriptor lacks byte-derived format: %#v", published.Validation)
	}
	t.Run("restore worker blocks unsafe evidence before POST", func(t *testing.T) {
		for _, scenario := range []string{"verified", "target mismatch", "downgrade", "route unavailable", "foreign target", "missing source version", "changed key", "changed archive", "late target change", "late archive change"} {
			t.Run(scenario, func(t *testing.T) {
				current := op.DeepCopy()
				scope := "sha256:" + strings.Repeat("d", 64)
				ref := &ha.MigrationObjectReference{Name: descriptor.Name, UID: string(descriptor.UID)}
				upload := ha.MigrationExecutionRequest{Version: "v1", Stage: "upload", OperationUID: string(op.UID),
					SourceID: r.SourceID, ReportID: r.ReportID, Target: r.Target, ScopeDigest: scope, VerificationDigest: r.VerificationDigest,
					ArchiveRef: ref, ArchiveDigest: published.Digest, ArchivePVCUID: published.PVCUID, SourceWorkload: current.Spec.SourceWorkload}
				var err error
				upload.RequestID, err = migrationprotocol.RequestID(upload)
				if err != nil {
					t.Fatal(err)
				}
				restore := upload
				restore.Stage, restore.UploadRequestID, restore.RecoveryKey = "restore", upload.RequestID, r.RecoveryKey.DeepCopy()
				restore.RequestID, err = migrationprotocol.RequestID(restore)
				if err != nil {
					t.Fatal(err)
				}
				current.Spec.ExecutionRequests = append(current.Spec.ExecutionRequests, upload, restore)
				current.Spec.ExecutionAttempts = append(current.Spec.ExecutionAttempts, ha.MigrationExecutionAttempt{Stage: "upload", RequestID: upload.RequestID}, ha.MigrationExecutionAttempt{Stage: "restore", RequestID: restore.RequestID})
				current.Spec.ExecutionDispatches = append(current.Spec.ExecutionDispatches, ha.MigrationExecutionAttempt{Stage: "upload", RequestID: upload.RequestID})
				current.Spec.Archive = &ha.MigrationArchive{BackupID: published.BackupID, AgentID: published.AgentID, Digest: published.Digest}
				current.Spec.RestoreScopeDigest = scope
				current.Spec.Approvals = append(current.Spec.Approvals,
					ha.MigrationApproval{ID: "restore", Approved: true, SourceUID: "source-uid", Digest: r.ReportID, TargetUID: r.Target.UID, ScopeDigest: scope, ArchiveDigest: published.Digest, VerificationDigest: r.VerificationDigest},
					ha.MigrationApproval{ID: "source-stop", Approved: true, SourceUID: "source-uid", Digest: r.ReportID, TargetUID: r.Target.UID})
				target := &hav1.HomeAssistant{ObjectMeta: metav1.ObjectMeta{Name: r.Target.Name, Namespace: op.Namespace, UID: types.UID(r.Target.UID)}, Spec: hav1.HomeAssistantSpec{Version: "2026.11.0"}}
				receipt := cm.DeepCopy()
				recovery := key.DeepCopy()
				data := []byte(archiveBytes)
				onboarding := &onboardingFake{}
				wantReason := ""
				switch scenario {
				case "verified":
					target.Spec.Version, onboarding.targetVersion = "2027.1.0", "2027.1.0"
				case "target mismatch":
					onboarding.targetVersion = "2026.12.2"
					wantReason = "TargetVersionMismatch"
				case "downgrade":
					target.Spec.Version, onboarding.targetVersion = "2026.10.0", "2026.10.0"
					wantReason = "TargetVersionDowngrade"
				case "route unavailable":
					onboarding.routeErr = errors.New("private upstream error")
					wantReason = "TargetRestoreRouteUnconfirmed"
				case "foreign target":
					target.UID = "replacement"
					wantReason = "target identity unavailable or changed"
				case "missing source version":
					wantReason = "archive evidence unavailable"
					changed := acceptedReceipt
					changed.SourceVersion = ""
					body, err := json.Marshal(changed)
					if err != nil {
						t.Fatal(err)
					}
					receipt.Data[backupDispatchReceiptKey] = string(body)
				case "changed key":
					recovery.ResourceVersion = "2"
					wantReason = "archive evidence unavailable"
				case "changed archive":
					data = append([]byte(nil), data...)
					data[len(data)/2] ^= 1
					wantReason = "verified archive unavailable"
				case "late target change":
					wantReason = "target identity unavailable or changed"
				case "late archive change":
					wantReason = "verified archive unavailable"
				}
				sourceEvidence := &corev1.ConfigMap{}
				if err := kube.Get(ctx, client.ObjectKey{Namespace: op.Namespace, Name: sourceEvidenceName(r.RequestID)}, sourceEvidence); err != nil {
					t.Fatal(err)
				}
				uploaded := OnboardingReceipt{Version: "v1", OperationUID: string(op.UID), RequestID: upload.RequestID, Stage: "upload",
					ArchiveDigest: published.Digest, BackupID: published.BackupID, AgentID: published.AgentID, ScopeDigest: scope, Phase: "Verified"}
				uploadData, err := json.Marshal(uploaded)
				if err != nil {
					t.Fatal(err)
				}
				controller := true
				uploadReceipt := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: OnboardingReceiptName(upload.RequestID), Namespace: op.Namespace,
					OwnerReferences: []metav1.OwnerReference{{APIVersion: ha.GroupVersion.String(), Kind: "HomeAssistantMigration", Name: op.Name, UID: op.UID, Controller: &controller}}},
					Data: map[string]string{onboardingReceiptKey: string(uploadData)}}
				clone := fake.NewClientBuilder().WithScheme(s).WithObjects(current, token.DeepCopy(), recovery, pvc.DeepCopy(), receipt, descriptor.DeepCopy(), sourceEvidence, target, uploadReceipt).Build()
				archiveDir := t.TempDir()
				if err := os.WriteFile(filepath.Join(archiveDir, "backup.tar"), data, 0600); err != nil {
					t.Fatal(err)
				}
				if scenario == "late target change" {
					onboarding.onBackupInfo = func() {
						currentTarget := &hav1.HomeAssistant{}
						if err := clone.Get(ctx, client.ObjectKeyFromObject(target), currentTarget); err != nil {
							t.Fatal(err)
						}
						currentTarget.UID = "replacement"
						if err := clone.Update(ctx, currentTarget); err != nil {
							t.Fatal(err)
						}
					}
				}
				if scenario == "late archive change" {
					onboarding.onBackupInfo = func() {
						if err := os.WriteFile(filepath.Join(archiveDir, "backup.tar"), []byte("changed"), 0600); err != nil {
							t.Fatal(err)
						}
					}
				}
				err = runOnboardingWorker(ctx, clone, s, op.Namespace, op.Name, "restore", restore.RequestID, archiveDir, onboarding)
				if scenario == "verified" {
					if err != nil || onboarding.restores != 1 {
						t.Fatalf("verified restore rejected: calls=%d err=%v", onboarding.restores, err)
					}
					if err := runOnboardingWorker(ctx, clone, s, op.Namespace, op.Name, "restore", restore.RequestID, archiveDir, onboarding); err != nil || onboarding.restores != 1 {
						t.Fatalf("restore retried: calls=%d err=%v", onboarding.restores, err)
					}
					return
				}
				if err == nil || !strings.Contains(err.Error(), wantReason) || onboarding.restores != 0 || strings.Contains(err.Error(), "private upstream") {
					t.Fatalf("unsafe restore was dispatched: calls=%d err=%v", onboarding.restores, err)
				}
				stored := &ha.HomeAssistantMigration{}
				if err := clone.Get(ctx, client.ObjectKeyFromObject(current), stored); err != nil {
					t.Fatal(err)
				}
				for _, dispatch := range stored.Spec.ExecutionDispatches {
					if dispatch.Stage == "restore" {
						t.Fatal("unsafe observation spent the restore dispatch")
					}
				}
			})
		}
	})
	t.Run("restore target is reobserved before dispatch", func(t *testing.T) {
		target := &hav1.HomeAssistant{ObjectMeta: metav1.ObjectMeta{Name: op.Spec.Target.Name, Namespace: op.Namespace, UID: types.UID(op.Spec.Target.UID)}, Spec: hav1.HomeAssistantSpec{Version: "2026.11.0"}}
		if err := kube.Create(ctx, target); err != nil {
			t.Fatal(err)
		}
		observer := &fakeTargetVersionReader{version: "2026.11.0"}
		if err := verifyOnboardingTarget(ctx, kube, op, observer); err != nil {
			t.Fatalf("bound target rejected: %v", err)
		}
		observer.version = "2026.12.2"
		if err := verifyOnboardingTarget(ctx, kube, op, observer); err == nil {
			t.Fatal("running target different from declaration accepted")
		}
		observer.version = "2026.11.0"
		observer.routeErr = errors.New("private upstream")
		if err := verifyOnboardingTarget(ctx, kube, op, observer); err == nil || strings.Contains(err.Error(), "private upstream") {
			t.Fatal("unconfirmed restore route accepted or leaked")
		}
		observer.routeErr = nil
		target.UID = "replacement"
		if err := kube.Update(ctx, target); err != nil {
			t.Fatal(err)
		}
		if err := verifyOnboardingTarget(ctx, kube, op, observer); err == nil {
			t.Fatal("replaced target accepted")
		}
	})
	t.Run("onboarding rechecks evidence and descriptor identity", func(t *testing.T) {
		next := ha.MigrationExecutionRequest{Stage: "upload", ArchiveRef: &ha.MigrationObjectReference{Name: descriptor.Name, UID: string(descriptor.UID)}, ArchiveDigest: published.Digest, ArchivePVCUID: published.PVCUID}
		if _, err := readOnboardingArchiveEvidence(ctx, kube, op, next); err != nil {
			t.Fatalf("valid evidence rejected: %v", err)
		}
		for _, change := range []func(*ha.MigrationExecutionRequest){
			func(n *ha.MigrationExecutionRequest) { n.ArchiveRef.UID = "other" },
			func(n *ha.MigrationExecutionRequest) { n.ArchiveDigest = "sha256:" + strings.Repeat("b", 64) },
			func(n *ha.MigrationExecutionRequest) { n.ArchivePVCUID = "other" },
		} {
			mutated := next.DeepCopy()
			change(mutated)
			if _, err := readOnboardingArchiveEvidence(ctx, kube, op, *mutated); err == nil {
				t.Fatal("foreign archive binding accepted")
			}
		}
	})
	t.Run("legacy descriptor is preserved on revalidation", func(t *testing.T) {
		legacy := descriptor.DeepCopy()
		published.Validation.Profile = ArchiveValidationProfile
		body, err := json.Marshal(published)
		if err != nil {
			t.Fatal(err)
		}
		legacy.Data["descriptor.json"] = string(body)
		sourceEvidence := &corev1.ConfigMap{}
		if err := kube.Get(ctx, client.ObjectKey{Namespace: op.Namespace, Name: sourceEvidenceName(r.RequestID)}, sourceEvidence); err != nil {
			t.Fatal(err)
		}
		clone := fake.NewClientBuilder().WithScheme(s).WithObjects(op.DeepCopy(), token.DeepCopy(), key.DeepCopy(), pvc.DeepCopy(), cm.DeepCopy(), sourceEvidence, legacy).Build()
		if err := ArchiveDispatchedBackup(ctx, descriptorUIDClient{clone}, observer, "default", "operation", r.RequestID, dir, time.Millisecond); err != nil {
			t.Fatalf("legacy descriptor was not reusable: %v", err)
		}
		after := &corev1.ConfigMap{}
		if err := clone.Get(ctx, client.ObjectKeyFromObject(legacy), after); err != nil || after.Data["descriptor.json"] != string(body) {
			t.Fatalf("legacy immutable descriptor changed: %v", err)
		}
	})
	t.Run("incomplete descriptor is revalidated without rewriting", func(t *testing.T) {
		incomplete := descriptor.DeepCopy()
		copy := published
		copy.Validation = nil
		body, err := json.Marshal(copy)
		if err != nil {
			t.Fatal(err)
		}
		incomplete.Data["descriptor.json"] = string(body)
		sourceEvidence := &corev1.ConfigMap{}
		if err := kube.Get(ctx, client.ObjectKey{Namespace: op.Namespace, Name: sourceEvidenceName(r.RequestID)}, sourceEvidence); err != nil {
			t.Fatal(err)
		}
		clone := fake.NewClientBuilder().WithScheme(s).WithObjects(op.DeepCopy(), token.DeepCopy(), key.DeepCopy(), pvc.DeepCopy(), cm.DeepCopy(), sourceEvidence, incomplete).Build()
		var group sync.WaitGroup
		errors := make(chan error, 3)
		for range 3 {
			group.Add(1)
			go func() {
				defer group.Done()
				errors <- ArchiveDispatchedBackup(ctx, descriptorUIDClient{clone}, observer, "default", "operation", r.RequestID, dir, time.Millisecond)
			}()
		}
		group.Wait()
		close(errors)
		for err := range errors {
			if err != nil {
				t.Fatalf("concurrent read-only revalidation failed: %v", err)
			}
		}
		after := &corev1.ConfigMap{}
		if err := clone.Get(ctx, client.ObjectKeyFromObject(incomplete), after); err != nil || after.Data["descriptor.json"] != string(body) {
			t.Fatalf("incomplete immutable descriptor changed: %v", err)
		}
		revalidated, proof, err := ReadValidatedBackupEvidence(ctx, clone, op, r)
		if err != nil || proof == nil || revalidated == nil || proof.Name == incomplete.Name || revalidated.Digest != published.Digest {
			t.Fatalf("separate validated descriptor unavailable: %#v %#v %v", revalidated, proof, err)
		}
		if _, err := ReadArchiveDescriptor(ctx, clone, op, pvc, dir, proof.Name, string(proof.UID)); err != nil {
			t.Fatalf("revalidated descriptor unavailable to onboarding worker: %v", err)
		}
		if err := ArchiveDispatchedBackup(ctx, descriptorUIDClient{clone}, observer, "default", "operation", r.RequestID, dir, time.Millisecond); err != nil {
			t.Fatalf("revalidation was not restart-safe: %v", err)
		}
		if source.calls != 1 {
			t.Fatal("revalidation repeated backup dispatch")
		}
	})
	t.Run("contradictory descriptor is not repaired", func(t *testing.T) {
		bad := descriptor.DeepCopy()
		copy := published
		copy.Digest = "sha256:" + strings.Repeat("f", 64)
		copy.Validation = nil
		body, err := json.Marshal(copy)
		if err != nil {
			t.Fatal(err)
		}
		bad.Data["descriptor.json"] = string(body)
		sourceEvidence := &corev1.ConfigMap{}
		if err := kube.Get(ctx, client.ObjectKey{Namespace: op.Namespace, Name: sourceEvidenceName(r.RequestID)}, sourceEvidence); err != nil {
			t.Fatal(err)
		}
		clone := fake.NewClientBuilder().WithScheme(s).WithObjects(op.DeepCopy(), token.DeepCopy(), key.DeepCopy(), pvc.DeepCopy(), cm.DeepCopy(), sourceEvidence, bad).Build()
		if err := ArchiveDispatchedBackup(ctx, descriptorUIDClient{clone}, observer, "default", "operation", r.RequestID, dir, time.Millisecond); err == nil {
			t.Fatal("foreign digest was silently repaired")
		}
		alternate := &corev1.ConfigMap{}
		if err := clone.Get(ctx, client.ObjectKey{Namespace: op.Namespace, Name: revalidatedDescriptorName(r.RequestID)}, alternate); err == nil {
			t.Fatal("contradictory evidence created a revalidated descriptor")
		}
	})
	allEvidence := &corev1.ConfigMapList{}
	if err := kube.List(ctx, allEvidence, client.InNamespace(op.Namespace)); err != nil {
		t.Fatal(err)
	}
	encodedEvidence, err := json.Marshal(allEvidence)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encodedEvidence), password) || strings.Contains(string(encodedEvidence), "private-token") {
		t.Fatal("archive or source evidence leaked a credential")
	}
	observer.afterDownload = func() { t.Fatal("offline observation attempted download") }
	observer.config = nil
	observer.details = nil
	if err := ArchiveDispatchedBackup(ctx, descriptorUIDClient{kube}, observer, "default", "operation", r.RequestID, dir, time.Millisecond); err != nil {
		t.Fatalf("offline restart: %v", err)
	}
	t.Run("descriptor-only hint does not establish provenance", func(t *testing.T) {
		descriptor := &corev1.ConfigMap{}
		sourceEvidence := &corev1.ConfigMap{}
		if err := kube.Get(ctx, client.ObjectKey{Namespace: op.Namespace, Name: "descriptor"}, descriptor); err != nil {
			t.Fatal(err)
		}
		if err := kube.Get(ctx, client.ObjectKey{Namespace: op.Namespace, Name: sourceEvidenceName(r.RequestID)}, sourceEvidence); err != nil {
			t.Fatal(err)
		}
		var d ArchiveDescriptor
		if err := migrationprotocol.Decode([]byte(descriptor.Data["descriptor.json"]), &d); err != nil {
			t.Fatal(err)
		}
		e := migrationprotocol.Evidence{Version: "v1", OperationUID: string(op.UID), RequestID: r.RequestID, Stage: r.Stage, SourceID: r.SourceID, TargetUID: r.Target.UID, ArchiveDescriptorRef: &ha.MigrationObjectReference{Name: descriptor.Name, UID: string(descriptor.UID)}, ArchiveDigest: d.Digest}
		b, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		yes := true
		hint := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "hint", Namespace: op.Namespace, UID: "hint-uid"}, Immutable: &yes, Data: map[string]string{"result": string(b)}}
		current := op.DeepCopy()
		current.Spec.Resolutions = []ha.MigrationResolution{{Version: "v1", Stage: r.Stage, RequestID: r.RequestID, Decision: "ObserveExternalResult", EvidenceRef: &ha.MigrationEvidenceReference{APIVersion: "v1", Kind: "ConfigMap", Name: hint.Name, UID: string(hint.UID), Key: "result"}}}
		clone := fake.NewClientBuilder().WithScheme(s).WithObjects(current, token.DeepCopy(), key.DeepCopy(), pvc.DeepCopy(), hint, descriptor, sourceEvidence).Build()
		if _, _, err := ReadValidatedBackupEvidence(ctx, clone, current, r); err == nil {
			t.Fatal("descriptor-only hint was promoted to provenance")
		}
		e.ArchiveDigest = "sha256:" + strings.Repeat("f", 64)
		b, _ = json.Marshal(e)
		hint.Data["result"] = string(b)
		if err := clone.Update(ctx, hint); err != nil {
			t.Fatal(err)
		}
		if _, _, err := ReadValidatedBackupEvidence(ctx, clone, current, r); err == nil {
			t.Fatal("foreign archive digest accepted")
		}
	})
	for _, scenario := range []string{"key version", "PVC UID", "missing provenance", "corrupt file", "missing descriptor", "lost descriptor response"} {
		t.Run(scenario, func(t *testing.T) {
			objects := make([]client.Object, 0, 7)
			for _, object := range []client.Object{&ha.HomeAssistantMigration{ObjectMeta: metav1.ObjectMeta{Name: op.Name, Namespace: op.Namespace}}, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "key", Namespace: op.Namespace}}, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "token", Namespace: op.Namespace}}, &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: pvc.Name, Namespace: op.Namespace}}, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: op.Namespace}}, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: sourceEvidenceName(r.RequestID), Namespace: op.Namespace}}, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "descriptor", Namespace: op.Namespace}}} {
				if err := kube.Get(ctx, client.ObjectKeyFromObject(object), object); err != nil {
					t.Fatal(err)
				}
				objects = append(objects, object)
			}
			clone := fake.NewClientBuilder().WithScheme(s).WithObjects(objects...).Build()
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "backup.tar"), []byte(archiveBytes), 0600); err != nil {
				t.Fatal(err)
			}
			get := func(obj client.Object) {
				t.Helper()
				if err := clone.Get(ctx, client.ObjectKeyFromObject(obj), obj); err != nil {
					t.Fatal(err)
				}
			}
			switch scenario {
			case "key version":
				v := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "key", Namespace: op.Namespace}}
				get(v)
				v.Data["key"] = []byte("rotated")
				if err := clone.Update(ctx, v); err != nil {
					t.Fatal(err)
				}
			case "PVC UID":
				v := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: pvc.Name, Namespace: op.Namespace}}
				get(v)
				v.UID = "replaced"
				if err := clone.Update(ctx, v); err != nil {
					t.Fatal(err)
				}
			case "missing provenance":
				v := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: sourceEvidenceName(r.RequestID), Namespace: op.Namespace}}
				get(v)
				if err := clone.Delete(ctx, v); err != nil {
					t.Fatal(err)
				}
			case "corrupt file":
				bad := []byte(archiveBytes)
				bad[512+136+50] ^= 1
				if err := os.WriteFile(filepath.Join(dir, "backup.tar"), bad, 0600); err != nil {
					t.Fatal(err)
				}
			case "missing descriptor", "lost descriptor response":
				v := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "descriptor", Namespace: op.Namespace}}
				get(v)
				if err := clone.Delete(ctx, v); err != nil {
					t.Fatal(err)
				}
			}
			var writer client.Client = descriptorUIDClient{clone}
			if scenario == "lost descriptor response" {
				writer = &loseArchiveCreateResponse{Client: writer}
			}
			err := ArchiveDispatchedBackup(ctx, writer, observer, "default", "operation", r.RequestID, dir, time.Millisecond)
			if scenario == "missing descriptor" || scenario == "lost descriptor response" {
				if err != nil {
					t.Fatal("offline publication recovery failed", err)
				}
				if _, _, err := ReadValidatedBackupEvidence(ctx, clone, op, r); err != nil {
					t.Fatal(err)
				}
			} else if err == nil {
				t.Fatal("unsafe evidence or bytes accepted")
			}
		})
	}
	if _, err := os.Stat(filepath.Join(dir, "backup.tar")); err != nil {
		t.Fatal("archive not stored")
	}
	if source.calls != 1 {
		t.Fatal("archive observation sent another POST")
	}
	if strings.Contains(cm.Data[backupDispatchReceiptKey], "private-token") || strings.Contains(cm.Data[backupDispatchReceiptKey], password) {
		t.Fatal("receipt leaked credentials")
	}
	if err := kube.Delete(ctx, cm); err != nil {
		t.Fatal(err)
	}
	if err := RunBackupWorker(ctx, kube, s, "default", "operation", r.RequestID, source); err == nil || source.calls != 1 {
		t.Fatal("lost receipt reopened POST permission")
	}
	other := op.DeepCopy()
	other.UID, other.ResourceVersion = "uid-2", ""
	for i := range other.Spec.Approvals {
		other.Spec.Approvals[i].OperationUID = string(other.UID)
	}
	r.OperationUID = "uid-2"
	r.RequestID, err = migrationprotocol.RequestID(r)
	if err != nil {
		t.Fatal(err)
	}
	other.Spec.ExecutionRequests = []ha.MigrationExecutionRequest{r}
	other.Spec.ExecutionAttempts = []ha.MigrationExecutionAttempt{{Stage: "backup", RequestID: r.RequestID}}
	other.Spec.ExecutionDispatches = nil
	kube2 := fake.NewClientBuilder().WithScheme(s).WithObjects(other, token.DeepCopy(), key.DeepCopy()).Build()
	lost := &loseWorkerDispatchResponse{Client: kube2}
	if err := RunBackupWorker(ctx, lost, s, "default", "operation", r.RequestID, source); err == nil || source.calls != 1 {
		t.Fatal("uncertain marker authorized POST")
	}
	if !lost.lost {
		t.Fatal("lost-response fixture did not commit the dispatch marker")
	}
	claimed := &ha.HomeAssistantMigration{}
	if err := kube2.Get(ctx, client.ObjectKeyFromObject(other), claimed); err != nil || len(claimed.Spec.ExecutionDispatches) != 1 || claimed.Spec.ExecutionDispatches[0] != (ha.MigrationExecutionAttempt{Stage: "backup", RequestID: r.RequestID}) {
		t.Fatal("lost response did not persist the expected dispatch marker", err)
	}
	if err := RunBackupWorker(ctx, kube2, s, "default", "operation", r.RequestID, source); err == nil || source.calls != 1 {
		t.Fatal("lost marker response reopened POST")
	}
	third := other.DeepCopy()
	third.UID = "uid-3"
	for i := range third.Spec.Approvals {
		third.Spec.Approvals[i].OperationUID = string(third.UID)
	}
	r.OperationUID = "uid-3"
	r.RequestID, err = migrationprotocol.RequestID(r)
	if err != nil {
		t.Fatal(err)
	}
	third.Spec.ExecutionRequests = []ha.MigrationExecutionRequest{r}
	third.Spec.ExecutionAttempts = []ha.MigrationExecutionAttempt{{Stage: "backup", RequestID: r.RequestID}}
	third.Spec.ExecutionDispatches = nil
	rotated := token.DeepCopy()
	rotated.ResourceVersion = "2"
	kube3 := fake.NewClientBuilder().WithScheme(s).WithObjects(third, rotated, key.DeepCopy()).Build()
	if err := RunBackupWorker(ctx, kube3, s, "default", "operation", r.RequestID, source); err == nil || source.calls != 1 || strings.Contains(err.Error(), "private-token") {
		t.Fatal("rotated credential permitted POST or leaked")
	}
	fourth := other.DeepCopy()
	fourth.UID = "uid-4"
	for i := range fourth.Spec.Approvals {
		fourth.Spec.Approvals[i].OperationUID = string(fourth.UID)
	}
	r.OperationUID = "uid-4"
	r.RequestID, err = migrationprotocol.RequestID(r)
	if err != nil {
		t.Fatal(err)
	}
	fourth.Spec.ExecutionRequests = []ha.MigrationExecutionRequest{r}
	fourth.Spec.ExecutionAttempts = []ha.MigrationExecutionAttempt{{Stage: "backup", RequestID: r.RequestID}}
	fourth.Spec.ExecutionDispatches = nil
	kube4 := fake.NewClientBuilder().WithScheme(s).WithObjects(fourth, token.DeepCopy(), key.DeepCopy()).Build()
	concurrent := &verifyingConcurrentSource{concurrentDispatchSource: &concurrentDispatchSource{backupReader: source.backupReader}, projections: source.projections}
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = RunBackupWorker(ctx, kube4, s, "default", "operation", r.RequestID, concurrent)
		}()
	}
	wg.Wait()
	if n := concurrent.calls.Load(); n != 1 {
		t.Fatalf("concurrent workers sent %d requests", n)
	}
	fifth := other.DeepCopy()
	fifth.UID = "uid-5"
	for i := range fifth.Spec.Approvals {
		fifth.Spec.Approvals[i].OperationUID = string(fifth.UID)
	}
	r.OperationUID = "uid-5"
	r.RequestID, err = migrationprotocol.RequestID(r)
	if err != nil {
		t.Fatal(err)
	}
	fifth.Spec.ExecutionRequests = []ha.MigrationExecutionRequest{r}
	fifth.Spec.ExecutionAttempts = []ha.MigrationExecutionAttempt{{Stage: "backup", RequestID: r.RequestID}}
	fifth.Spec.ExecutionDispatches = nil
	kube5 := fake.NewClientBuilder().WithScheme(s).WithObjects(fifth, token.DeepCopy(), key.DeepCopy()).Build()
	bad := &verifyingDispatchSource{dispatchSource: source.dispatchSource, projections: map[string][]byte{"TodoItems/todo.test": []byte(`{"entityId":"todo.test","items":[]}`)}}
	if err := RunBackupWorker(ctx, kube5, s, "default", "operation", r.RequestID, bad); err == nil || source.calls != 1 {
		t.Fatal("verification mismatch permitted POST")
	}
}

func TestWorkerReadsOnlyAcceptedMarkedRequest(t *testing.T) {
	s := runtime.NewScheme()
	if err := ha.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	if err := corev1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	d := "sha256:" + strings.Repeat("a", 64)
	items := []ha.MigrationVerificationItem{{Kind: "TodoItems", ID: "todo.test", ExpectedDigest: d}}
	vd, err := migrationprotocol.VerificationDigest(items)
	if err != nil {
		t.Fatal(err)
	}
	secret := &ha.MigrationSecretIdentity{Name: "credential", Key: "token", UID: "secret-uid", ResourceVersion: "1"}
	r := ha.MigrationExecutionRequest{Version: "v1", Stage: "backup", OperationUID: "uid", SourceID: "https://source.example", SourceEndpoint: "https://source.example", ReportID: "report", Target: ha.MigrationTarget{Name: "target", UID: "target-uid"}, ScopeDigest: d, VerificationDigest: vd, ArchiveStorage: &ha.MigrationArchiveStorage{PVCName: "archive", DescriptorName: "descriptor"}, SourceToken: secret, RecoveryKey: secret}
	r.RequestID, err = migrationprotocol.RequestID(r)
	if err != nil {
		t.Fatal(err)
	}
	op := &ha.HomeAssistantMigration{ObjectMeta: metav1.ObjectMeta{Name: "operation", Namespace: "default", UID: "uid"}, Spec: ha.HomeAssistantMigrationSpec{ExecutionProtocol: "v1", SourceID: r.SourceID, ReportID: r.ReportID, Target: r.Target, Verification: items, ExecutionRequests: []ha.MigrationExecutionRequest{r}}}
	kube := fake.NewClientBuilder().WithScheme(s).WithObjects(op).Build()
	if _, err := ReadWorkerRequest(context.Background(), kube, "default", "operation", "backup", r.RequestID); err == nil {
		t.Fatal("unmarked request accepted")
	}
	op.Spec.ExecutionAttempts = []ha.MigrationExecutionAttempt{{Stage: "backup", RequestID: r.RequestID}}
	if err := kube.Update(context.Background(), op); err != nil {
		t.Fatal(err)
	}
	got, err := ReadWorkerRequest(context.Background(), kube, "default", "operation", "backup", r.RequestID)
	if err != nil || got.RequestID != r.RequestID {
		t.Fatal("marked request rejected", err)
	}
	op.Spec.CancelRequested = true
	if err := kube.Update(context.Background(), op); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadWorkerRequest(context.Background(), kube, "default", "operation", "backup", r.RequestID); err == nil {
		t.Fatal("cancelled worker accepted")
	}
}

func TestWorkerReadsPinnedCredentialWithoutLeakingRotatedValue(t *testing.T) {
	s := runtime.NewScheme()
	if err := corev1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "token", Namespace: "default", UID: "uid", ResourceVersion: "1"}, Data: map[string][]byte{"token": []byte("private-token")}}
	kube := fake.NewClientBuilder().WithScheme(s).WithObjects(secret).Build()
	id := &ha.MigrationSecretIdentity{Name: "token", Key: "token", UID: "uid", ResourceVersion: "1"}
	value, err := ReadPinnedCredential(context.Background(), kube, "default", id)
	if err != nil || string(value) != "private-token" {
		t.Fatalf("credential unavailable: %v", err)
	}
	id.ResourceVersion = "2"
	if _, err := ReadPinnedCredential(context.Background(), kube, "default", id); err == nil || strings.Contains(err.Error(), "private-token") {
		t.Fatalf("unsafe credential error: %v", err)
	}
}
