package migration

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
)

func TestImportFloorIsPausedOwnedCreateOnlyAndRetryable(t *testing.T) {
	report := &Report{
		SourceID: "source",
		Target:   Target{Namespace: "default", Name: "target", UID: "target-uid"},
		Objects: []ReportObject{
			{
				Kind:           "Floor",
				SourceID:       "floor-id",
				Name:           floorName("floor-id"),
				Classification: ClassificationImportable,
				Proposal:       json.RawMessage(`{"name":"Ground","icon":"","level":0}`),
			},
		},
	}
	if err := report.Finalize(); err != nil {
		t.Fatal(err)
	}
	target := &hav1.HomeAssistant{
		ObjectMeta: metav1.ObjectMeta{Name: "target", Namespace: "default", UID: "target-uid"},
	}
	migration := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "migration",
			Namespace: "default",
			UID:       "migration-uid",
		},
		Spec: hav1alpha1.HomeAssistantMigrationSpec{
			SourceID: report.SourceID,
			Target:   hav1alpha1.MigrationTarget{Name: "target", UID: "target-uid"},
			ReportID: report.ID,
		},
	}
	scheme := importTestScheme(t)
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(target, migration).Build()
	request := ImportRequest{
		Report:    report,
		ReportID:  report.ID,
		Namespace: "default",
		Name:      "migration",
		Confirmed: true,
		Scheme:    scheme,
	}
	if _, err := Import(context.Background(), kube, request); err != nil {
		t.Fatal(err)
	}
	floor := &hav1.HomeAssistantFloor{}
	if err := kube.Get(context.Background(), types.NamespacedName{Namespace: "default", Name: floorName("floor-id")}, floor); err != nil {
		t.Fatal(err)
	}
	owner := metav1.GetControllerOf(floor)
	if owner == nil || owner.UID != "migration-uid" ||
		floor.Annotations["ha.homeassistant.io/migration-paused"] != "true" ||
		floor.Annotations["ha.homeassistant.io/migration-source-id"] != "floor-id" ||
		floor.Spec.Name != "Ground" ||
		floor.Spec.Level == nil ||
		*floor.Spec.Level != 0 {
		t.Fatalf("floor=%#v", floor)
	}
	retry, err := Import(context.Background(), kube, request)
	if err != nil {
		t.Fatalf("exact retry: %v", err)
	}
	if retry.CreatedDeclarations != 0 {
		t.Fatalf("retry reported %d newly created declarations", retry.CreatedDeclarations)
	}
	floor.Spec.Name = "user change"
	if err := kube.Update(context.Background(), floor); err != nil {
		t.Fatal(err)
	}
	result, err := Import(context.Background(), kube, request)
	if err == nil || result == nil || !result.Partial {
		t.Fatalf("collision was not reported: %#v %v", result, err)
	}
}

func TestImportPersistsResolvedExecutionInput(t *testing.T) {
	report := &Report{SourceID: "https://ha.example.test", Target: Target{Namespace: "default", Name: "target", UID: "target-uid"}}
	if err := report.Finalize(); err != nil {
		t.Fatal(err)
	}
	scheme := importTestScheme(t)
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(&hav1.HomeAssistant{
		ObjectMeta: metav1.ObjectMeta{Name: "target", Namespace: "default", UID: "target-uid"},
	}).Build()
	digest := "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	result, err := Import(context.Background(), kube, ImportRequest{
		Report: report, ReportID: report.ID, Namespace: "default", Name: "migration", Confirmed: true, Scheme: scheme,
		ExecutionInput: &ResolvedExecutionInput{
			SourceWorkload:               &hav1alpha1.MigrationSourceWorkload{Kind: "Deployment", Name: "source", UID: "source-uid"},
			ArchiveStorage:               &hav1alpha1.MigrationArchiveStorage{PVCName: "archive", DescriptorName: "descriptor"},
			TargetVerificationCredential: &hav1alpha1.MigrationSecretIdentity{Name: "target-token", Key: "token", UID: "target-token-uid", ResourceVersion: "17"},
			Verification:                 []hav1alpha1.MigrationVerificationItem{{Kind: "TodoItems", ID: "todo", ExpectedDigest: digest}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Migration.Spec.SourceWorkload == nil || result.Migration.Spec.SourceWorkload.UID != "source-uid" ||
		result.Migration.Spec.ArchiveStorage == nil || result.Migration.Spec.ArchiveStorage.PVCName != "archive" ||
		len(result.Migration.Spec.Verification) != 1 || result.Migration.Spec.Verification[0].ExpectedDigest != digest {
		t.Fatalf("execution input not persisted: %#v", result.Migration.Spec)
	}
	if result.Migration.Spec.ExecutionProtocol != "v1" {
		t.Fatalf("execution protocol = %q, want v1", result.Migration.Spec.ExecutionProtocol)
	}
	if got := result.Migration.Spec.TargetVerificationCredential; got == nil || got.UID != "target-token-uid" || got.ResourceVersion != "17" {
		t.Fatalf("target credential identity not persisted: %#v", got)
	}
}

func TestImportRejectsChangedAcceptedExecutionInput(t *testing.T) {
	report := &Report{SourceID: "https://ha.example.test", Target: Target{Namespace: "default", Name: "target", UID: "target-uid"}}
	if err := report.Finalize(); err != nil {
		t.Fatal(err)
	}
	scheme := importTestScheme(t)
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(&hav1.HomeAssistant{
		ObjectMeta: metav1.ObjectMeta{Name: "target", Namespace: "default", UID: "target-uid"},
	}).Build()
	digest := "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	request := ImportRequest{
		Report: report, ReportID: report.ID, Namespace: "default", Name: "migration", Confirmed: true, Scheme: scheme,
		ExecutionInput: &ResolvedExecutionInput{
			SourceWorkload: &hav1alpha1.MigrationSourceWorkload{Kind: "Deployment", Name: "source", UID: "source-uid"},
			ArchiveStorage: &hav1alpha1.MigrationArchiveStorage{PVCName: "archive", DescriptorName: "descriptor"},
			Verification:   []hav1alpha1.MigrationVerificationItem{{Kind: "TodoItems", ID: "todo", ExpectedDigest: digest}},
		},
	}
	if _, err := Import(context.Background(), kube, request); err != nil {
		t.Fatal(err)
	}
	request.ExecutionInput.Verification[0].ID = "replacement"
	if _, err := Import(context.Background(), kube, request); err == nil {
		t.Fatal("changed accepted verification set was reused")
	}
}

func TestImportWithoutExecutionInputPreservesLegacyProtocol(t *testing.T) {
	report := &Report{SourceID: "source", Target: Target{Namespace: "default", Name: "target", UID: "target-uid"}}
	if err := report.Finalize(); err != nil {
		t.Fatal(err)
	}
	scheme := importTestScheme(t)
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(&hav1.HomeAssistant{
		ObjectMeta: metav1.ObjectMeta{Name: "target", Namespace: "default", UID: "target-uid"},
	}).Build()
	result, err := Import(context.Background(), kube, ImportRequest{
		Report: report, ReportID: report.ID, Namespace: "default", Name: "legacy", Confirmed: true, Scheme: scheme,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Migration.Spec.ExecutionProtocol != "" || result.Migration.Spec.SourceWorkload != nil ||
		result.Migration.Spec.ArchiveStorage != nil || len(result.Migration.Spec.Verification) != 0 {
		t.Fatalf("legacy import changed protocol: %#v", result.Migration.Spec)
	}
}

func TestImportPartialErrorContainsOperationIdentityAndDeclarationCount(t *testing.T) {
	report := &Report{
		SourceID: "source", Target: Target{Namespace: "default", Name: "target", UID: "target-uid"},
		Objects: []ReportObject{{
			Kind: "Floor", SourceID: "floor", Name: floorName("floor"), Classification: ClassificationImportable,
			Proposal: json.RawMessage(`{"name":"Ground","icon":"","level":0}`),
		}},
	}
	if err := report.Finalize(); err != nil {
		t.Fatal(err)
	}
	scheme := importTestScheme(t)
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		&hav1.HomeAssistant{ObjectMeta: metav1.ObjectMeta{Name: "target", Namespace: "default", UID: "target-uid"}},
		&hav1.HomeAssistantFloor{ObjectMeta: metav1.ObjectMeta{Name: floorName("floor"), Namespace: "default"}},
	).Build()
	result, err := Import(context.Background(), kube, ImportRequest{
		Report: report, ReportID: report.ID, Namespace: "default", Name: "migration", Confirmed: true, Scheme: scheme,
	})
	var partial *PartialImportError
	if !errors.As(err, &partial) {
		t.Fatalf("error = %v, want partial error", err)
	}
	if result == nil || !result.Partial || partial.OperationName != "migration" || partial.CreatedDeclarations != 0 {
		t.Fatalf("partial result = %#v, error = %#v", result, partial)
	}
	if result.Name != "migration" {
		t.Fatalf("partial result lacks safe operation identity: %#v", result)
	}
}

func TestImportPartialRetryPreservesOperationUIDAndCreatedDeclarationCount(t *testing.T) {
	report := &Report{
		SourceID: "source", Target: Target{Namespace: "default", Name: "target", UID: "target-uid"},
		Objects: []ReportObject{
			{Kind: "Floor", SourceID: "first", Name: floorName("first"), Classification: ClassificationImportable, Proposal: json.RawMessage(`{"name":"First","icon":"","level":0}`)},
			{Kind: "Floor", SourceID: "second", Name: floorName("second"), Classification: ClassificationImportable, Proposal: json.RawMessage(`{"name":"Second","icon":"","level":1}`)},
		},
	}
	if err := report.Finalize(); err != nil {
		t.Fatal(err)
	}
	scheme := importTestScheme(t)
	createdOperations := 0
	operationUID := types.UID("operation-uid")
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		&hav1.HomeAssistant{ObjectMeta: metav1.ObjectMeta{Name: "target", Namespace: "default", UID: "target-uid"}},
		&hav1.HomeAssistantFloor{ObjectMeta: metav1.ObjectMeta{Name: floorName("second"), Namespace: "default"}},
	).WithInterceptorFuncs(interceptor.Funcs{
		Create: func(ctx context.Context, next client.WithWatch, object client.Object, opts ...client.CreateOption) error {
			if operation, ok := object.(*hav1alpha1.HomeAssistantMigration); ok {
				createdOperations++
				operation.UID = operationUID
				if err := next.Create(ctx, object, opts...); err != nil {
					return err
				}
				persisted := &hav1alpha1.HomeAssistantMigration{}
				if err := next.Get(ctx, client.ObjectKeyFromObject(operation), persisted); err != nil {
					return err
				}
				persisted.UID = operationUID
				return next.Update(ctx, persisted)
			}
			return next.Create(ctx, object, opts...)
		},
	}).Build()
	request := ImportRequest{Report: report, ReportID: report.ID, Namespace: "default", Name: "migration", Confirmed: true, Scheme: scheme}
	first, err := Import(context.Background(), kube, request)
	if err == nil || first == nil || !first.Partial || first.CreatedDeclarations != 1 || first.UID == "" {
		t.Fatalf("first partial import = %#v, %v", first, err)
	}
	second, err := Import(context.Background(), kube, request)
	if err == nil || second == nil || !second.Partial || second.CreatedDeclarations != 0 || second.UID != first.UID {
		t.Fatalf("retry partial import = %#v, %v", second, err)
	}
}

func TestImportEmptyReportAndMissingSecretScheme(t *testing.T) {
	report := &Report{SourceID: "source", Target: Target{Namespace: "default", Name: "target", UID: "target-uid"}, Objects: []ReportObject{}}
	if err := report.Finalize(); err != nil {
		t.Fatal(err)
	}
	scheme := importTestScheme(t)
	target := &hav1.HomeAssistant{ObjectMeta: metav1.ObjectMeta{Name: "target", Namespace: "default", UID: "target-uid"}}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(target).Build()
	req := ImportRequest{Report: report, ReportID: report.ID, Namespace: "default", Name: "migration", Confirmed: true, SecretData: map[string][]byte{"key": []byte("value")}}
	if _, err := Import(context.Background(), kube, req); err == nil {
		t.Fatal("missing scheme accepted")
	}
	if err := kube.Get(context.Background(), types.NamespacedName{Namespace: "default", Name: "migration"}, &hav1alpha1.HomeAssistantMigration{}); err == nil {
		t.Fatal("partial operation created")
	}
	req.SecretData = nil
	if _, err := Import(context.Background(), kube, req); err != nil {
		t.Fatalf("empty array import failed: %v", err)
	}
}

func importTestReport(t *testing.T) *Report {
	t.Helper()
	report := &Report{
		SourceID: "source",
		Target:   Target{Namespace: "default", Name: "target", UID: "target-uid"},
		Objects: []ReportObject{
			{
				Kind:           "Integration",
				SourceID:       "entry",
				Name:           "todo",
				Classification: ClassificationUnsupported,
				Reason:         "unverified",
			},
		},
	}
	if err := report.Finalize(); err != nil {
		t.Fatal(err)
	}
	return report
}

func importTestClient(t *testing.T, objects ...runtime.Object) *fake.ClientBuilder {
	t.Helper()
	scheme := importTestScheme(t)
	return fake.NewClientBuilder().WithScheme(scheme).WithRuntimeObjects(objects...)
}

func importTestScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := hav1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := hav1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	return scheme
}

func TestImportCreatesOnlyMigrationAndSafelyReusesExactRetry(t *testing.T) {
	report := importTestReport(t)
	target := &hav1.HomeAssistant{
		ObjectMeta: metav1.ObjectMeta{Name: "target", Namespace: "default", UID: "target-uid"},
	}
	kube := importTestClient(t, target).Build()
	request := ImportRequest{
		Report:    report,
		ReportID:  report.ID,
		Namespace: "default",
		Name:      "migration",
		Confirmed: true,
	}
	result, err := Import(context.Background(), kube, request)
	if err != nil || result.Reused || result.Migration.Spec.ReportID != report.ID || result.Migration.Spec.ExecutionProtocol != "" {
		t.Fatalf("Import() = %#v, %v", result, err)
	}
	retry, err := Import(context.Background(), kube, request)
	if err != nil || !retry.Reused || retry.Migration.Spec.ExecutionProtocol != "" {
		t.Fatalf("safe retry = %#v, %v", retry, err)
	}
	stored := &hav1alpha1.HomeAssistantMigration{}
	if err := kube.Get(context.Background(), types.NamespacedName{Namespace: "default", Name: "migration"}, stored); err != nil {
		t.Fatal(err)
	}
}

func TestImportBindsSourceEndpointToApprovedReport(t *testing.T) {
	report := importTestReport(t)
	report.SourceID = "https://source.example.test"
	if err := report.Finalize(); err != nil {
		t.Fatal(err)
	}
	target := &hav1.HomeAssistant{ObjectMeta: metav1.ObjectMeta{Name: "target", Namespace: "default", UID: "target-uid"}}
	kube := importTestClient(t, target).Build()
	result, err := Import(context.Background(), kube, ImportRequest{Report: report, ReportID: report.ID, Namespace: "default", Name: "migration", Confirmed: true})
	if err != nil {
		t.Fatal(err)
	}
	if result.Migration.Spec.SourceEndpoint != report.SourceID {
		t.Fatal("endpoint is not bound to approved source")
	}
}

func TestImportRejectsUnconfirmedReportTargetAndNameCollisions(t *testing.T) {
	report := importTestReport(t)
	target := &hav1.HomeAssistant{
		ObjectMeta: metav1.ObjectMeta{Name: "target", Namespace: "default", UID: "target-uid"},
	}
	existing := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{Name: "migration", Namespace: "default"},
		Spec: hav1alpha1.HomeAssistantMigrationSpec{
			SourceID: "other",
			Target:   hav1alpha1.MigrationTarget{Name: "target", UID: "target-uid"},
			ReportID: "other",
		},
	}
	kube := importTestClient(t, target, existing).Build()
	request := ImportRequest{
		Report:    report,
		ReportID:  report.ID,
		Namespace: "default",
		Name:      "migration",
	}
	if _, err := Import(context.Background(), kube, request); err == nil {
		t.Fatal("unconfirmed import succeeded")
	}
	request.Confirmed = true
	if _, err := Import(context.Background(), kube, request); err == nil {
		t.Fatal("colliding migration succeeded")
	}
	report.Target.UID = "wrong"
	if err := report.Finalize(); err != nil {
		t.Fatal(err)
	}
	request.ReportID = report.ID
	request.Name = "other-migration"
	if _, err := Import(context.Background(), kube, request); err == nil {
		t.Fatal("wrong target UID succeeded")
	}
}

func TestImportRejectsReportForDifferentNamespaceBeforeCreatingResources(t *testing.T) {
	report := importTestReport(t)
	target := &hav1.HomeAssistant{
		ObjectMeta: metav1.ObjectMeta{Name: "target", Namespace: "other", UID: "target-uid"},
	}
	kube := importTestClient(t, target).Build()
	_, err := Import(
		context.Background(),
		kube,
		ImportRequest{
			Report:    report,
			ReportID:  report.ID,
			Namespace: "other",
			Name:      "migration",
			Confirmed: true,
		},
	)
	if err == nil {
		t.Fatal("accepted report for a different namespace")
	}
	stored := &hav1alpha1.HomeAssistantMigration{}
	if err := kube.Get(context.Background(), types.NamespacedName{Namespace: "other", Name: "migration"}, stored); err == nil {
		t.Fatal("created migration for wrong namespace")
	}
}

func TestImportPersistsSourceTokenReferenceAndRejectsChangedRetry(t *testing.T) {
	report := importTestReport(t)
	target := &hav1.HomeAssistant{ObjectMeta: metav1.ObjectMeta{Name: "target", Namespace: "default", UID: "target-uid"}}
	kube := importTestClient(t, target).Build()
	ref := &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: "source-token"}, Key: "token"}
	recovery := &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: "recovery"}, Key: "key"}
	request := ImportRequest{Report: report, ReportID: report.ID, Namespace: "default", Name: "migration", Confirmed: true, SourceTokenSecretRef: ref, RecoveryKeySecretRef: recovery}
	result, err := Import(context.Background(), kube, request)
	if err != nil || result.Migration.Spec.SourceTokenSecretRef == nil || result.Migration.Spec.SourceTokenSecretRef.Name != "source-token" {
		t.Fatalf("result=%#v err=%v", result, err)
	}
	if _, err := Import(context.Background(), kube, request); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if result.Migration.Spec.RecoveryKeySecretRef == nil || result.Migration.Spec.RecoveryKeySecretRef.Name != "recovery" {
		t.Fatal("recovery reference was not stored")
	}
	request.RecoveryKeySecretRef = &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: "other"}, Key: "key"}
	if _, err := Import(context.Background(), kube, request); err == nil {
		t.Fatal("changed recovery reference accepted")
	}
	request.RecoveryKeySecretRef = recovery
	request.SourceTokenSecretRef = &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: "other"}, Key: "token"}
	if _, err := Import(context.Background(), kube, request); err == nil {
		t.Fatal("changed source credential reference was accepted on retry")
	}
}

func TestImportPersistsApprovedBackupScopeDigest(t *testing.T) {
	report := importTestReport(t)
	include := true
	report.Backup = &BackupPreflight{Status: "Ready", Protected: true, IncludeDatabase: &include, IncludeAllAddons: &include, IncludeAddons: json.RawMessage(`null`), IncludeFolders: json.RawMessage(`null`),
		AgentIDs: []string{"backup.local"}}
	if err := report.Finalize(); err != nil {
		t.Fatal(err)
	}
	want, err := BackupScopeDigest(report.Backup)
	if err != nil {
		t.Fatal(err)
	}
	target := &hav1.HomeAssistant{ObjectMeta: metav1.ObjectMeta{Name: "target", Namespace: "default", UID: "target-uid"}}
	kube := importTestClient(t, target).Build()
	result, err := Import(context.Background(), kube, ImportRequest{
		Report: report, ReportID: report.ID, Namespace: "default", Name: "migration", Confirmed: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Migration.Spec.BackupScopeDigest != want {
		t.Fatal("approved scope digest was not persisted")
	}
}

func TestConvertReportFailsClosedForUnverifiedImportableKind(t *testing.T) {
	report := importTestReport(t)
	report.Objects[0].Classification = ClassificationImportable
	if err := ConvertReport(report); err == nil {
		t.Fatal("unverified conversion succeeded")
	}
}

func TestImportResumesPartialSecretCreationWithoutUpdatingMigration(t *testing.T) {
	report := importTestReport(t)
	target := &hav1.HomeAssistant{
		ObjectMeta: metav1.ObjectMeta{Name: "target", Namespace: "default", UID: "target-uid"},
	}
	existing := &hav1alpha1.HomeAssistantMigration{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "migration",
			Namespace: "default",
			UID:       "migration-uid",
		},
		Spec: hav1alpha1.HomeAssistantMigrationSpec{
			SourceID: report.SourceID,
			Target: hav1alpha1.MigrationTarget{
				Name: report.Target.Name,
				UID:  report.Target.UID,
			},
			ReportID: report.ID,
		},
	}
	scheme := importTestScheme(t)
	kube := fake.NewClientBuilder().
		WithScheme(scheme).
		WithRuntimeObjects(target, existing).
		Build()
	result, err := Import(
		context.Background(),
		kube,
		ImportRequest{
			Report:     report,
			ReportID:   report.ID,
			Namespace:  "default",
			Name:       "migration",
			Confirmed:  true,
			SecretData: map[string][]byte{"available": []byte("private")},
			Scheme:     scheme,
		},
	)
	if err != nil || !result.Reused || result.Secret == nil ||
		len(result.Secret.OwnerReferences) != 1 ||
		result.Secret.OwnerReferences[0].UID != existing.UID {
		t.Fatalf("partial import retry = %#v, %v", result, err)
	}
}
