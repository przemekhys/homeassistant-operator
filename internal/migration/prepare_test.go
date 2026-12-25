package migration

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
)

func TestDecodeExecutionInputSampleYAMLAndRejectDuplicates(t *testing.T) {
	raw, err := os.ReadFile("../../config/samples/migration/migration-input.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeExecutionInputBytes(raw); err != nil {
		t.Fatalf("sample YAML rejected: %v", err)
	}
	for _, suffix := range []string{"\nschemaVersion: migration-input/v1\n", "\n---\nschemaVersion: migration-input/v1\n"} {
		if _, err := DecodeExecutionInputBytes(append(append([]byte(nil), raw...), suffix...)); err == nil {
			t.Fatal("duplicate field or additional document accepted")
		}
	}
}

type prepareVerificationSource struct{}

func (prepareVerificationSource) ReadMigrationVerification(_ context.Context, _ string, kind, id string) ([]byte, error) {
	return json.Marshal(migrationprotocol.TodoItems{EntityID: id, Items: []migrationprotocol.TodoItem{}})
}

func TestDecodeExecutionInputIsStrictAndDoesNotAcceptDigestsOrUIDs(t *testing.T) {
	raw := []byte(`{
		"schemaVersion":"migration-input/v1",
		"sourceWorkload":{"kind":"Deployment","name":"source"},
		"archiveStorage":{"pvcName":"archive","descriptorName":"descriptor"},
		"verification":[{"kind":"TodoItems","id":"todo"}]
	}`)
	input, err := DecodeExecutionInputBytes(raw)
	if err != nil {
		t.Fatal(err)
	}
	if input.SourceWorkload.Name != "source" || len(input.Verification) != 1 {
		t.Fatalf("unexpected input: %#v", input)
	}
	for _, invalid := range [][]byte{
		[]byte(strings.Replace(string(raw), `"kind":"Deployment"`, `"Kind":"Deployment"`, 1)),
		[]byte(strings.Replace(string(raw), `"id":"todo"`, `"id":"todo","ID":"other"`, 1)),
		[]byte(`{"schemaVersion":"migration-input/v1","sourceWorkload":{"kind":"Deployment","name":"source","uid":"forged"},"archiveStorage":{"pvcName":"archive","descriptorName":"descriptor"},"verification":[{"kind":"TodoItems","id":"todo"}]}`),
		[]byte(`{"schemaVersion":"migration-input/v1","sourceWorkload":{"kind":"Deployment","name":"source"},"archiveStorage":{"pvcName":"archive","descriptorName":"descriptor"},"verification":[{"kind":"TodoItems","id":"todo","expectedDigest":"sha256:` + strings.Repeat("a", 64) + `"}]}`),
		[]byte(`{"schemaVersion":"migration-input/v2","sourceWorkload":{"kind":"Deployment","name":"source"},"archiveStorage":{"pvcName":"archive","descriptorName":"descriptor"},"verification":[{"kind":"TodoItems","id":"todo"}]}`),
	} {
		if _, err := DecodeExecutionInputBytes(invalid); err == nil {
			t.Fatalf("invalid migration input accepted: %s", invalid)
		}
	}
}

func TestPrepareInputRejectsUnsafeEndpointAndInvalidVerification(t *testing.T) {
	valid := PrepareInput{
		SourceEndpoint: "https://ha.example.test",
		Verification: []hav1alpha1.MigrationVerificationItem{{
			Kind: "TodoItems", ID: "todo", ExpectedDigest: "sha256:" + strings.Repeat("a", 64),
		}},
		SourceWorkloadNamespace: "home",
		OperationNamespace:      "home",
		SourceWorkload:          &hav1alpha1.MigrationSourceWorkload{Kind: "Deployment", Name: "source", UID: "source-uid"},
		SourceTokenSecretRef:    &SecretReference{Name: "source-token", Key: "token", UID: "source-token-uid"},
		RecoveryKeySecretRef:    &SecretReference{Name: "recovery-key", Key: "key", UID: "recovery-key-uid"},
	}
	if err := ValidatePrepareInput(valid); err != nil {
		t.Fatal(err)
	}
	for _, endpoint := range []string{
		"https://token@ha.example.test", "https://ha.example.test/?token=x",
		"https://ha.example.test/#fragment", "ftp://ha.example.test",
	} {
		input := valid
		input.SourceEndpoint = endpoint
		if err := ValidatePrepareInput(input); err == nil {
			t.Fatalf("unsafe endpoint accepted: %s", endpoint)
		}
	}
	empty := valid
	empty.Verification = nil
	if err := ValidatePrepareInput(empty); err == nil {
		t.Fatal("empty verification accepted")
	}
	duplicate := valid
	duplicate.Verification = append(duplicate.Verification, duplicate.Verification[0])
	if err := ValidatePrepareInput(duplicate); err == nil {
		t.Fatal("duplicate verification accepted")
	}
	crossNamespace := valid
	crossNamespace.SourceWorkloadNamespace = "other"
	if err := ValidatePrepareInput(crossNamespace); err == nil {
		t.Fatal("cross namespace source workload accepted")
	}
}

func TestPrepareInputRequiresImmutableAndDistinctIdentities(t *testing.T) {
	valid := PrepareInput{
		SourceEndpoint:          "https://ha.example.test",
		OperationNamespace:      "home",
		SourceWorkloadNamespace: "home",
		SourceWorkload:          &hav1alpha1.MigrationSourceWorkload{Kind: "Deployment", Name: "source", UID: "workload-uid"},
		SourceTokenSecretRef:    &SecretReference{Name: "source", Key: "token", UID: "source-uid"},
		RecoveryKeySecretRef:    &SecretReference{Name: "recovery", Key: "key", UID: "recovery-uid"},
		Verification: []hav1alpha1.MigrationVerificationItem{{
			Kind: "TodoItems", ID: "todo", ExpectedDigest: "sha256:" + strings.Repeat("a", 64),
		}},
	}
	if err := ValidatePrepareInput(valid); err != nil {
		t.Fatal(err)
	}

	duplicate := valid
	duplicate.RecoveryKeySecretRef = &SecretReference{Name: "source", Key: "token", UID: "another-uid"}
	if err := ValidatePrepareInput(duplicate); err == nil {
		t.Fatal("credential key collision accepted")
	}
	missingUID := valid
	missingUID.SourceWorkload = &hav1alpha1.MigrationSourceWorkload{Kind: "Deployment", Name: "source"}
	if err := ValidatePrepareInput(missingUID); err == nil {
		t.Fatal("workload without UID accepted")
	}

	object := &metav1.PartialObjectMetadata{ObjectMeta: metav1.ObjectMeta{Name: "source", UID: types.UID("uid")}}
	if err := ImmutableObjectIdentity(object, "source", "uid"); err != nil {
		t.Fatal(err)
	}
	if err := ImmutableObjectIdentity(object, "source", "other"); err == nil {
		t.Fatal("different UID accepted")
	}

	frozen := FreezeVerification(valid.Verification)
	valid.Verification[0].ID = "mutated"
	if frozen[0].ID != "todo" {
		t.Fatal("verification set was not copied")
	}
}

func TestPrepareInputRejectsVerificationOverflowAndWorkloadIdentityChanges(t *testing.T) {
	valid := PrepareInput{
		SourceEndpoint:          "https://ha.example.test",
		OperationNamespace:      "home",
		SourceWorkloadNamespace: "home",
		SourceWorkload:          &hav1alpha1.MigrationSourceWorkload{Kind: "Deployment", Name: "source", UID: "workload-uid"},
		SourceTokenSecretRef:    &SecretReference{Name: "source", Key: "token", UID: "source-uid"},
		RecoveryKeySecretRef:    &SecretReference{Name: "recovery", Key: "key", UID: "recovery-uid"},
		Verification: []hav1alpha1.MigrationVerificationItem{{
			Kind: "TodoItems", ID: "todo", ExpectedDigest: "sha256:" + strings.Repeat("a", 64),
		}},
	}
	tooMany := valid
	tooMany.Verification = make([]hav1alpha1.MigrationVerificationItem, 257)
	for index := range tooMany.Verification {
		tooMany.Verification[index] = hav1alpha1.MigrationVerificationItem{
			Kind: "TodoItems", ID: string(rune(index + 1)), ExpectedDigest: "sha256:" + strings.Repeat("a", 64),
		}
	}
	if err := ValidatePrepareInput(tooMany); err == nil {
		t.Fatal("more than 256 verification items accepted")
	}

	object := &metav1.PartialObjectMetadata{ObjectMeta: metav1.ObjectMeta{Name: "replacement", UID: "replacement-uid"}}
	if err := ImmutableObjectIdentity(object, valid.SourceWorkload.Name, valid.SourceWorkload.UID); err == nil {
		t.Fatal("changed workload name and UID accepted")
	}
}

func TestResolveExecutionInputRejectsMissingOrReplacedWorkload(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := appsv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	input := ExecutionInput{
		SchemaVersion:  "migration-input/v1",
		SourceWorkload: SourceWorkloadInput{Kind: "Deployment", Name: "source"},
		ArchiveStorage: ArchiveStorageInput{PVCName: "archive", DescriptorName: "descriptor"},
		Verification:   []hav1alpha1.MigrationVerificationItem{{Kind: "TodoItems", ID: "todo"}},
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).Build()
	if _, _, err := ResolveExecutionInput(context.Background(), kube, prepareVerificationSource{}, "token", "home", input); err == nil {
		t.Fatal("missing workload accepted")
	}
}

func TestResolveExecutionInputReadsWorkloadUIDAndVerificationDigests(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := appsv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(&appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "source", Namespace: "home", UID: types.UID("workload-uid")},
	}).Build()
	input, err := DecodeExecutionInputBytes([]byte(`{
		"schemaVersion":"migration-input/v1",
		"sourceWorkload":{"kind":"Deployment","name":"source"},
		"archiveStorage":{"pvcName":"archive","descriptorName":"descriptor"},
		"verification":[{"kind":"TodoItems","id":"todo"}]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	workload, verification, err := ResolveExecutionInput(
		context.Background(), kube, prepareVerificationSource{}, "token", "home", input,
	)
	if err != nil {
		t.Fatal(err)
	}
	if workload.UID != "workload-uid" {
		t.Fatalf("workload UID = %q", workload.UID)
	}
	projection, _ := prepareVerificationSource{}.ReadMigrationVerification(context.Background(), "", "TodoItems", "todo")
	want, err := migrationprotocol.ProjectionDigest("TodoItems", "todo", projection)
	if err != nil {
		t.Fatal(err)
	}
	if len(verification) != 1 || verification[0].ExpectedDigest != want {
		t.Fatalf("verification was not authoritatively digested: %#v", verification)
	}
}

func TestResolveExecutionInputReturnsFrozenAuthoritativeVerification(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := appsv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(&appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "source", Namespace: "home", UID: types.UID("workload-uid")},
	}).Build()
	input := ExecutionInput{
		SchemaVersion:  "migration-input/v1",
		SourceWorkload: SourceWorkloadInput{Kind: "Deployment", Name: "source"},
		ArchiveStorage: ArchiveStorageInput{PVCName: "archive", DescriptorName: "descriptor"},
		Verification:   []hav1alpha1.MigrationVerificationItem{{Kind: "TodoItems", ID: "todo"}},
	}
	_, resolved, err := ResolveExecutionInput(context.Background(), kube, prepareVerificationSource{}, "token", "home", input)
	if err != nil {
		t.Fatal(err)
	}
	input.Verification[0].ID = "mutated"
	if resolved[0].ID != "todo" || resolved[0].ExpectedDigest == "" {
		t.Fatalf("resolved verification was not frozen: %#v", resolved)
	}
}

type rejectingVerificationSource struct{}

func (rejectingVerificationSource) ReadMigrationVerification(context.Context, string, string, string) ([]byte, error) {
	return nil, errors.New("entity verification unavailable")
}

func (rejectingVerificationSource) ListMigrationVerificationCandidates(_ context.Context, _ string, kind string) ([]string, error) {
	if kind != "EntityRegistryIdentity" {
		return nil, errors.New("unsupported kind")
	}
	return []string{"person.admin", "sun.sun"}, nil
}

func TestResolveExecutionInputSuggestsAvailableRegistryIdentifiers(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := appsv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(&appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "source", Namespace: "home", UID: types.UID("workload-uid")},
	}).Build()
	input := ExecutionInput{
		SchemaVersion:  "migration-input/v1",
		SourceWorkload: SourceWorkloadInput{Kind: "Deployment", Name: "source"},
		ArchiveStorage: ArchiveStorageInput{PVCName: "archive", DescriptorName: "descriptor"},
		Verification:   []hav1alpha1.MigrationVerificationItem{{Kind: "EntityRegistryIdentity", ID: "zone.home"}},
	}
	_, _, err := ResolveExecutionInput(context.Background(), kube, rejectingVerificationSource{}, "token", "home", input)
	if err == nil || !strings.Contains(err.Error(), "person.admin") || !strings.Contains(err.Error(), "sun.sun") {
		t.Fatalf("rejected selector lacks registry suggestions: %v", err)
	}
}

func TestExecutionInputAcceptsOptionalArchiveStorageClass(t *testing.T) {
	input, err := DecodeExecutionInputBytes([]byte(`{
		"schemaVersion":"migration-input/v1",
		"sourceWorkload":{"kind":"Deployment","name":"source"},
		"archiveStorage":{"pvcName":"archive","descriptorName":"descriptor","storageClassName":"longhorn"},
		"verification":[{"kind":"TodoItems","id":"todo"}]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if input.ArchiveStorage.StorageClassName == nil || *input.ArchiveStorage.StorageClassName != "longhorn" {
		t.Fatalf("archive storage class = %v", input.ArchiveStorage.StorageClassName)
	}
	if _, err := DecodeExecutionInputBytes([]byte(`{
		"schemaVersion":"migration-input/v1",
		"sourceWorkload":{"kind":"Deployment","name":"source"},
		"archiveStorage":{"pvcName":"archive","descriptorName":"descriptor","storageClassName":" "},
		"verification":[{"kind":"TodoItems","id":"todo"}]
	}`)); err == nil {
		t.Fatal("blank archive storage class accepted")
	}
}
