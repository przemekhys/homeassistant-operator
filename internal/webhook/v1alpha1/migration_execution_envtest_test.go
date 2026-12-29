package v1alpha1

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/migration"
	"github.com/przemekhys/homeassistant-operator/internal/migration/testutil"
	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	"sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/webhook"
)

func TestLegacyApprovalRenewalEnvtest(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	scheme := runtime.NewScheme()
	if err := hav1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := rbacv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	env := &envtest.Environment{CRDDirectoryPaths: []string{filepath.Join("..", "..", "..", "config", "crd", "bases")}}
	cfg, err := env.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := env.Stop(); err != nil {
			t.Error(err)
		}
	}()
	admin, err := client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		t.Fatal(err)
	}
	grantMigrationOperator(t, ctx, admin)
	grantMigrationIdentity(t, ctx, admin, rbacv1.Subject{Kind: "User", Name: "alice"})
	grantMigrationIdentity(t, ctx, admin, rbacv1.Subject{Kind: "User", Name: "bob"})
	op := testutil.ValidOperation()
	op.Name, op.Namespace, op.UID = "legacy-renewal", "default", ""
	if err := admin.Create(ctx, op); err != nil {
		t.Fatal(err)
	}
	if err := admin.Get(ctx, client.ObjectKeyFromObject(op), op); err != nil {
		t.Fatal(err)
	}
	request := testutil.AcceptedBackupRequest(op)
	request.BackupCommandAcknowledged = true
	request.RequestID, err = migrationprotocol.RequestID(request)
	if err != nil {
		t.Fatal(err)
	}
	verification, err := migrationprotocol.VerificationDigest(op.Spec.Verification)
	if err != nil {
		t.Fatal(err)
	}
	op.Spec.Approvals = []hav1alpha1.MigrationApproval{
		{ID: "backup-settings-stable", OperationUID: string(op.UID), SourceUID: op.Spec.SourceWorkload.UID,
			Digest: op.Spec.ReportID, ScopeDigest: request.ScopeDigest, TargetUID: op.Spec.Target.UID,
			VerificationDigest: verification, Approved: true},
		{ID: "backup", OperationUID: string(op.UID), SourceUID: op.Spec.SourceWorkload.UID,
			Digest: op.Spec.ReportID, ScopeDigest: request.ScopeDigest, TargetUID: op.Spec.Target.UID,
			VerificationDigest: verification, BackupCommandAcknowledged: true, Approved: true},
	}
	op.Spec.ExecutionRequests = []hav1alpha1.MigrationExecutionRequest{request}
	if err := admin.Update(ctx, op); err != nil {
		t.Fatalf("seed accepted request: %v", err)
	}
	if err := admin.Get(ctx, client.ObjectKeyFromObject(op), op); err != nil {
		t.Fatal(err)
	}
	// Simulate data written by the previous controller before installing the
	// current webhooks; the immutable accepted request remains unchanged.
	for i := range op.Spec.Approvals {
		op.Spec.Approvals[i].OperationUID = ""
	}
	if err := admin.Update(ctx, op); err != nil {
		t.Fatalf("seed legacy approvals: %v", err)
	}
	env.WebhookInstallOptions.Paths = []string{filepath.Join("..", "..", "..", "config", "webhook")}
	if err := env.WebhookInstallOptions.PrepWithoutInstalling(); err != nil {
		t.Fatal(err)
	}
	startMigrationExecutionWebhook(t, ctx, cfg, scheme, env, "system:serviceaccount:default:operator", []string{"alice"}, nil)
	if err := env.WebhookInstallOptions.Install(cfg); err != nil {
		t.Fatal(err)
	}
	bob := impersonatedClient(t, cfg, scheme, rest.ImpersonationConfig{UserName: "bob"})
	if _, err := migration.ApproveStage(ctx, bob, op.Namespace, op.Name, "backup", true); err == nil {
		t.Fatal("unconfigured identity renewed a legacy approval")
	}
	alice := impersonatedClient(t, cfg, scheme, rest.ImpersonationConfig{UserName: "alice"})
	for _, stage := range []string{"backup-settings-stable", "backup"} {
		if _, err := migration.ApproveStage(ctx, alice, op.Namespace, op.Name, stage, true); err != nil {
			t.Fatalf("renew %s through admission: %v", stage, err)
		}
	}
	current := &hav1alpha1.HomeAssistantMigration{}
	if err := admin.Get(ctx, client.ObjectKeyFromObject(op), current); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(current.Spec.ExecutionRequests, []hav1alpha1.MigrationExecutionRequest{request}) ||
		len(current.Spec.ExecutionDispatches) != 0 {
		t.Fatalf("renewal changed accepted request or created a dispatch: %#v", current.Spec)
	}
	if err := migrationprotocol.ValidateNewRequest(current, request); err != nil {
		t.Fatalf("renewed approvals do not bind the accepted request: %v", err)
	}
}

func TestMigrationExecutionAdmissionEnvtest(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	scheme := runtime.NewScheme()
	if err := hav1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := rbacv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	env := &envtest.Environment{
		CRDDirectoryPaths: []string{filepath.Join("..", "..", "..", "config", "crd", "bases")},
		WebhookInstallOptions: envtest.WebhookInstallOptions{
			Paths: []string{filepath.Join("..", "..", "..", "config", "webhook")},
		},
	}
	cfg, err := env.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := env.Stop(); err != nil {
			t.Error(err)
		}
	}()
	operatorUsername := "system:serviceaccount:default:operator"
	adminClient, err := client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		t.Fatal(err)
	}
	grantMigrationOperator(t, ctx, adminClient)
	startMigrationExecutionWebhook(t, ctx, cfg, scheme, env, operatorUsername, []string{"alice"}, []string{"migration-approvers"})
	operatorConfig := rest.CopyConfig(cfg)
	operatorConfig.Impersonate = rest.ImpersonationConfig{UserName: operatorUsername}
	k8sClient, err := client.New(operatorConfig, client.Options{Scheme: scheme})
	if err != nil {
		t.Fatal(err)
	}
	op := testutil.ValidOperation()
	op.Name, op.Namespace, op.UID = "migration", "default", ""
	if err := k8sClient.Create(ctx, op); err != nil {
		t.Fatal(err)
	}
	if err := k8sClient.Get(ctx, client.ObjectKey{Name: op.Name, Namespace: op.Namespace}, op); err != nil {
		t.Fatal(err)
	}
	token := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: op.Spec.SourceTokenSecretRef.Name, Namespace: op.Namespace},
		Data: map[string][]byte{op.Spec.SourceTokenSecretRef.Key: []byte("test-source-token")}}
	key := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: op.Spec.RecoveryKeySecretRef.Name, Namespace: op.Namespace},
		Data: map[string][]byte{op.Spec.RecoveryKeySecretRef.Key: []byte("test-recovery-key")}}
	for _, secret := range []*corev1.Secret{token, key} {
		if err := adminClient.Create(ctx, secret); err != nil {
			t.Fatal(err)
		}
	}
	request := testutil.AcceptedBackupRequest(op)
	request.SourceToken.UID, request.SourceToken.ResourceVersion = string(token.UID), token.ResourceVersion
	request.RecoveryKey.UID, request.RecoveryKey.ResourceVersion = string(key.UID), key.ResourceVersion
	request.BackupCommandAcknowledged = true
	request.RequestID, err = migrationprotocol.RequestID(request)
	if err != nil {
		t.Fatal(err)
	}
	verification, err := migrationprotocol.VerificationDigest(op.Spec.Verification)
	if err != nil {
		t.Fatal(err)
	}
	op.Spec.Approvals = []hav1alpha1.MigrationApproval{
		{ID: "backup-settings-stable", OperationUID: string(op.UID), SourceUID: op.Spec.SourceWorkload.UID, Digest: op.Spec.ReportID, ScopeDigest: request.ScopeDigest, TargetUID: op.Spec.Target.UID, Approved: true},
		{ID: "backup", OperationUID: string(op.UID), SourceUID: op.Spec.SourceWorkload.UID, Digest: op.Spec.ReportID, ScopeDigest: request.ScopeDigest, TargetUID: op.Spec.Target.UID, VerificationDigest: verification, BackupCommandAcknowledged: true, Approved: true},
	}
	op.Spec.ExecutionRequests = []hav1alpha1.MigrationExecutionRequest{request}
	op.Spec.ExecutionAttempts = []hav1alpha1.MigrationExecutionAttempt{{Stage: "backup", RequestID: request.RequestID}}
	if err := k8sClient.Update(ctx, op); err != nil {
		t.Fatalf("operator request/attempt update must pass real admission: %v", err)
	}
	if err := k8sClient.Get(ctx, client.ObjectKey{Name: op.Name, Namespace: op.Namespace}, op); err != nil {
		t.Fatal(err)
	}
	op.Spec.ExecutionDispatches = []hav1alpha1.MigrationExecutionAttempt{{Stage: "backup", RequestID: request.RequestID}}
	if err := k8sClient.Update(ctx, op); err != nil {
		t.Fatalf("operator update must pass real admission: %v", err)
	}
	workerConfig := rest.CopyConfig(cfg)
	workerConfig.Impersonate = rest.ImpersonationConfig{UserName: "system:serviceaccount:default:migration-worker"}
	workerClient, err := client.New(workerConfig, client.Options{Scheme: scheme})
	if err != nil {
		t.Fatal(err)
	}
	workerObject := op.DeepCopy()
	workerObject.Spec.Approvals[0].Approved = false
	if err := workerClient.Update(ctx, workerObject); err == nil ||
		!strings.Contains(err.Error(), "forbidden") {
		t.Fatalf("worker approval update must be forbidden before admission, got %v", err)
	}

	// An interactive user with RBAC but no admission opt-in is rejected by the
	// identity boundary, while the explicitly configured user is allowed.
	grantMigrationIdentity(t, ctx, adminClient, rbacv1.Subject{Kind: "User", Name: "bob"})
	grantMigrationIdentity(t, ctx, adminClient, rbacv1.Subject{Kind: "User", Name: "alice"})
	approval := op.DeepCopy()
	approval.Spec.Approvals = append(approval.Spec.Approvals, hav1alpha1.MigrationApproval{
		ID: "source-stop", Digest: op.Spec.ReportID, SourceUID: op.Spec.SourceWorkload.UID, Approved: true,
	})
	bobClient := impersonatedClient(t, cfg, scheme, rest.ImpersonationConfig{UserName: "bob"})
	if err := bobClient.Update(ctx, approval.DeepCopy()); err == nil || !strings.Contains(err.Error(), "denied") {
		t.Fatalf("unconfigured user must be denied by admission, got %v", err)
	}
	aliceClient := impersonatedClient(t, cfg, scheme, rest.ImpersonationConfig{UserName: "alice"})
	if err := aliceClient.Update(ctx, approval); err != nil {
		t.Fatalf("configured CLI user approval rejected: %v", err)
	}
	observationRole := &rbacv1.Role{
		ObjectMeta: metav1.ObjectMeta{Name: "migration-observation", Namespace: "default"},
		Rules: []rbacv1.PolicyRule{{
			APIGroups: []string{""}, Resources: []string{"configmaps", "secrets"},
			Verbs: []string{"get", "create"},
		}},
	}
	if err := adminClient.Create(ctx, observationRole); err != nil {
		t.Fatal(err)
	}
	if err := adminClient.Create(ctx, &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: "migration-observation-alice", Namespace: "default"},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: observationRole.Name},
		Subjects:   []rbacv1.Subject{{Kind: "User", Name: "alice"}},
	}); err != nil {
		t.Fatal(err)
	}
	receipt := migration.BackupDispatchReceipt{
		RequestID: request.RequestID, OperationUID: string(op.UID), TargetUID: request.Target.UID,
		ReportID: request.ReportID, ScopeDigest: request.ScopeDigest, SourceVersion: "2026.11.0",
		Phase: "Accepted", JobID: "original-job",
	}
	receiptJSON, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	controller := true
	receiptCM := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: migration.WorkerReceiptName(request.RequestID), Namespace: op.Namespace,
			OwnerReferences: []metav1.OwnerReference{{APIVersion: hav1alpha1.GroupVersion.String(),
				Kind: "HomeAssistantMigration", Name: op.Name, UID: op.UID, Controller: &controller}}},
		Data: map[string]string{"receipt.json": string(receiptJSON)},
	}
	if err := adminClient.Create(ctx, receiptCM); err != nil {
		t.Fatal(err)
	}
	view, err := migration.RequestBackupOutcomeObservation(ctx, aliceClient, op.Namespace, op.Name, "original-job", true)
	if err != nil || view.State != "ObservationRequested" {
		t.Fatalf("observation command through admission = %#v, %v", view, err)
	}
	updated := &hav1alpha1.HomeAssistantMigration{}
	if err := adminClient.Get(ctx, client.ObjectKeyFromObject(op), updated); err != nil {
		t.Fatal(err)
	}
	if len(updated.Spec.Resolutions) != 1 || updated.Spec.Resolutions[0].RequestID != request.RequestID ||
		!reflect.DeepEqual(updated.Spec.ExecutionDispatches, op.Spec.ExecutionDispatches) {
		t.Fatalf("observation changed dispatch or lacked a bound resolution: %#v", updated.Spec)
	}
	next := testutil.ValidOperation()
	next.Name, next.Namespace, next.UID = "retry", op.Namespace, ""
	next.Spec.ArchiveStorage.PVCName = "retry-archive"
	next.Spec.ArchiveStorage.DescriptorName = "retry-descriptor"
	if err := k8sClient.Create(ctx, next); err != nil {
		t.Fatal(err)
	}
	if _, err := migration.AcknowledgeBackupRetry(ctx, bobClient, op.Namespace, op.Name, next.Name, true, true); err == nil {
		t.Fatal("unconfigured identity acknowledged retry")
	}
	viewRetry, err := migration.AcknowledgeBackupRetry(ctx, aliceClient, op.Namespace, op.Name, next.Name, true, true)
	if err != nil || viewRetry.State != "RiskAcknowledged" {
		t.Fatalf("retry command through admission = %#v, %v", viewRetry, err)
	}
	if err := adminClient.Get(ctx, client.ObjectKeyFromObject(next), next); err != nil {
		t.Fatal(err)
	}
	if next.Spec.RetryOf == nil || next.Spec.RetryOf.UID != string(op.UID) ||
		next.Spec.RetryOf.RequestID != request.RequestID || len(next.Spec.Approvals) != 1 ||
		next.Spec.Approvals[0].ID != "retry-risk" || len(next.Spec.ExecutionDispatches) != 0 {
		t.Fatalf("retry was not recorded atomically without dispatch: %#v", next.Spec)
	}
}

func impersonatedClient(t *testing.T, cfg *rest.Config, scheme *runtime.Scheme, impersonate rest.ImpersonationConfig) client.Client {
	t.Helper()
	impersonated := rest.CopyConfig(cfg)
	impersonated.Impersonate = impersonate
	k8sClient, err := client.New(impersonated, client.Options{Scheme: scheme})
	if err != nil {
		t.Fatal(err)
	}
	return k8sClient
}

func grantMigrationIdentity(t *testing.T, ctx context.Context, k8sClient client.Client, subject rbacv1.Subject) {
	t.Helper()
	binding := &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: "migration-" + subject.Name, Namespace: "default"},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: "migration-operator"},
		Subjects:   []rbacv1.Subject{subject},
	}
	if err := k8sClient.Create(ctx, binding); err != nil {
		t.Fatal(err)
	}
}

func grantMigrationOperator(t *testing.T, ctx context.Context, k8sClient client.Client) {
	t.Helper()
	role := &rbacv1.Role{
		ObjectMeta: metav1.ObjectMeta{Name: "migration-operator", Namespace: "default"},
		Rules: []rbacv1.PolicyRule{{
			APIGroups: []string{"ha.homeassistant.io"},
			Resources: []string{"homeassistantmigrations", "homeassistantmigrations/status"},
			Verbs:     []string{"create", "get", "update"},
		}},
	}
	if err := k8sClient.Create(ctx, role); err != nil {
		t.Fatal(err)
	}
	binding := &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: "migration-operator", Namespace: "default"},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: role.Name},
		Subjects:   []rbacv1.Subject{{Kind: "ServiceAccount", Namespace: "default", Name: "operator"}},
	}
	if err := k8sClient.Create(ctx, binding); err != nil {
		t.Fatal(err)
	}
}

func startMigrationExecutionWebhook(t *testing.T, ctx context.Context, cfg *rest.Config, scheme *runtime.Scheme, env *envtest.Environment, operatorUsername string, cliUsers, cliGroups []string) {
	t.Helper()
	options := env.WebhookInstallOptions
	mgr, err := ctrl.NewManager(cfg, ctrl.Options{
		Scheme: scheme,
		WebhookServer: webhook.NewServer(webhook.Options{
			Host: options.LocalServingHost, Port: options.LocalServingPort, CertDir: options.LocalServingCertDir,
		}),
		Metrics: server.Options{BindAddress: "0"}, HealthProbeBindAddress: "0",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := SetupMigrationExecutionAdmission(mgr, MigrationAdmissionIdentities{
		OperatorUsername: operatorUsername,
		// Interactive usernames are configured separately from the
		// service-account list; group membership comes from the request.
		CLIUsernames:    append([]string{"system:serviceaccount:default:migration-cli"}, cliUsers...),
		CLIGroups:       cliGroups,
		WorkerUsernames: []string{"system:serviceaccount:default:migration-worker"},
		WorkerBase:      "migration-worker",
	}); err != nil {
		t.Fatal(err)
	}
	if err := SetupHomeAssistantMigrationWebhookWithManager(mgr); err != nil {
		t.Fatal(err)
	}
	go func() { _ = mgr.Start(ctx) }()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := tls.Dial("tcp", fmt.Sprintf("%s:%d", options.LocalServingHost, options.LocalServingPort), &tls.Config{InsecureSkipVerify: true}) //nolint:gosec // test-only server readiness
		if err == nil {
			_ = conn.Close()
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("migration execution webhook server did not become ready")
}
