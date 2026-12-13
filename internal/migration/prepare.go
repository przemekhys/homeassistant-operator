package migration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"reflect"
	"strings"

	yamlv3 "gopkg.in/yaml.v3"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
)

// VerificationReader obtains an allowlisted non-secret HA projection.
type VerificationReader interface {
	ReadMigrationVerification(context.Context, string, string, string) ([]byte, error)
}

// VerificationCandidateLister is optional assistance for a rejected selector.
// Implementations must return identifiers only, never entity attributes.
type VerificationCandidateLister interface {
	ListMigrationVerificationCandidates(context.Context, string, string) ([]string, error)
}

// PrepareInput is the non-secret, user-supplied portion of migration-input/v1.
// Kubernetes identities and expected digests are obtained by authoritative
// reads before the operation is accepted.
type PrepareInput struct {
	SourceEndpoint          string
	OperationNamespace      string
	SourceWorkloadNamespace string
	SourceWorkload          *hav1alpha1.MigrationSourceWorkload
	SourceTokenSecretRef    *SecretReference
	RecoveryKeySecretRef    *SecretReference
	Verification            []hav1alpha1.MigrationVerificationItem
}

// SecretReference intentionally stores only identity, never a secret value.
type SecretReference struct {
	Name string
	Key  string
	UID  string
}

// ExecutionInput is the strictly decoded, non-secret migration-input/v1
// document. Authoritative reads populate all immutable IDs and digests after
// decoding; user-supplied values cannot replace those observations.
type ExecutionInput struct {
	SchemaVersion            string                                 `json:"schemaVersion"`
	SourceWorkload           SourceWorkloadInput                    `json:"sourceWorkload"`
	ArchiveStorage           ArchiveStorageInput                    `json:"archiveStorage"`
	TargetVerificationSecret *corev1.SecretKeySelector              `json:"targetVerificationSecret,omitempty"`
	Verification             []hav1alpha1.MigrationVerificationItem `json:"verification"`
}

type SourceWorkloadInput struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

type ArchiveStorageInput struct {
	PVCName        string `json:"pvcName"`
	DescriptorName string `json:"descriptorName"`
	// StorageClassName selects the class for the operator-created archive PVC.
	// It is needed when the cluster has zero or multiple default classes.
	StorageClassName *string `json:"storageClassName,omitempty"`
}

// DecodeExecutionInput accepts exactly migration-input/v1 and rejects unknown
// fields so input additions cannot silently change a reviewed operation.
func DecodeExecutionInput(reader io.Reader) (ExecutionInput, error) {
	var input ExecutionInput
	raw, err := io.ReadAll(io.LimitReader(reader, (1<<20)+1))
	if err != nil || len(raw) > 1<<20 {
		return ExecutionInput{}, fmt.Errorf("decode migration input: cannot read document or document is too large")
	}
	documents := yamlv3.NewDecoder(bytes.NewReader(raw))
	var document yamlv3.Node
	if err := documents.Decode(&document); err != nil {
		return ExecutionInput{}, fmt.Errorf("decode migration input: invalid document")
	}
	var extra yamlv3.Node
	if err := documents.Decode(&extra); err != io.EOF {
		return ExecutionInput{}, fmt.Errorf("decode migration input: multiple documents are not allowed")
	}
	jsonData, err := yaml.YAMLToJSONStrict(raw)
	if err != nil {
		return ExecutionInput{}, fmt.Errorf("decode migration input: invalid YAML or duplicate field")
	}
	if err := validateExactJSONFields(jsonData, reflect.TypeOf(input)); err != nil {
		return ExecutionInput{}, fmt.Errorf("decode migration input: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(jsonData))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return ExecutionInput{}, fmt.Errorf("decode migration input: %w", err)
	}
	if decoder.Decode(&struct{}{}) != io.EOF {
		return ExecutionInput{}, fmt.Errorf("decode migration input: multiple documents are not allowed")
	}
	if input.SchemaVersion != "migration-input/v1" {
		return ExecutionInput{}, fmt.Errorf("unsupported migration input schema version")
	}
	if (input.SourceWorkload.Kind != "Deployment" && input.SourceWorkload.Kind != "StatefulSet") ||
		strings.TrimSpace(input.SourceWorkload.Name) == "" {
		return ExecutionInput{}, fmt.Errorf("migration input requires a supported source workload")
	}
	if strings.TrimSpace(input.ArchiveStorage.PVCName) == "" ||
		strings.TrimSpace(input.ArchiveStorage.DescriptorName) == "" {
		return ExecutionInput{}, fmt.Errorf("migration input requires archive storage")
	}
	if input.ArchiveStorage.StorageClassName != nil &&
		(strings.TrimSpace(*input.ArchiveStorage.StorageClassName) == "" || len(*input.ArchiveStorage.StorageClassName) > 253) {
		return ExecutionInput{}, fmt.Errorf("migration input archive storage class is invalid")
	}
	if len(input.Verification) == 0 || len(input.Verification) > 256 {
		return ExecutionInput{}, fmt.Errorf("migration input requires 1 to 256 verification items")
	}
	if err := validateVerificationSelectors(input.Verification); err != nil {
		return ExecutionInput{}, err
	}
	return input, nil
}

// encoding/json accepts case-insensitive struct keys; migration inputs must
// instead have exactly the documented field names at every nesting level.
func validateExactJSONFields(raw []byte, typ reflect.Type) error {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	if string(raw) == "null" {
		return nil
	}
	switch typ.Kind() {
	case reflect.Slice:
		var values []json.RawMessage
		if err := json.Unmarshal(raw, &values); err != nil {
			return err
		}
		for _, value := range values {
			if err := validateExactJSONFields(value, typ.Elem()); err != nil {
				return err
			}
		}
	case reflect.Struct:
		var values map[string]json.RawMessage
		if err := json.Unmarshal(raw, &values); err != nil {
			return err
		}
		fields := make(map[string]reflect.Type)
		var collect func(reflect.Type)
		collect = func(t reflect.Type) {
			for i := 0; i < t.NumField(); i++ {
				field := t.Field(i)
				name := strings.Split(field.Tag.Get("json"), ",")[0]
				if field.Anonymous && name == "" && field.Type.Kind() == reflect.Struct {
					collect(field.Type)
				} else if field.IsExported() && name != "" && name != "-" {
					fields[name] = field.Type
				}
			}
		}
		collect(typ)
		for name, value := range values {
			fieldType, found := fields[name]
			if !found {
				return fmt.Errorf("unknown or incorrectly cased field %q", name)
			}
			if err := validateExactJSONFields(value, fieldType); err != nil {
				return err
			}
		}
	}
	return nil
}

// DecodeExecutionInputBytes is useful to callers that have already read an
// explicitly supplied configuration file.
func DecodeExecutionInputBytes(raw []byte) (ExecutionInput, error) {
	return DecodeExecutionInput(bytes.NewReader(raw))
}

// ResolveExecutionInput obtains immutable workload identity from Kubernetes and
// expected verification digests from the source. None of these values may be
// supplied by the execution-config document.
func ResolveExecutionInput(
	ctx context.Context,
	kube client.Reader,
	source VerificationReader,
	token string,
	namespace string,
	input ExecutionInput,
) (*hav1alpha1.MigrationSourceWorkload, []hav1alpha1.MigrationVerificationItem, error) {
	if kube == nil || source == nil || strings.TrimSpace(token) == "" || strings.TrimSpace(namespace) == "" {
		return nil, nil, fmt.Errorf("resolve migration input requires Kubernetes reader, source reader, token, and namespace")
	}
	workload := &hav1alpha1.MigrationSourceWorkload{
		Kind: input.SourceWorkload.Kind,
		Name: input.SourceWorkload.Name,
	}
	var object metav1.PartialObjectMetadata
	object.SetGroupVersionKind(workloadGVK(workload.Kind))
	if err := kube.Get(ctx, types.NamespacedName{Namespace: namespace, Name: workload.Name}, &object); err != nil {
		return nil, nil, fmt.Errorf("read source workload: %w", err)
	}
	if object.GetUID() == "" {
		return nil, nil, fmt.Errorf("source workload has no UID")
	}
	workload.UID = string(object.GetUID())

	verification := make([]hav1alpha1.MigrationVerificationItem, 0, len(input.Verification))
	for _, selector := range input.Verification {
		projection, err := source.ReadMigrationVerification(ctx, token, selector.Kind, selector.ID)
		if err != nil {
			if lister, ok := source.(VerificationCandidateLister); ok {
				if candidates, listErr := lister.ListMigrationVerificationCandidates(ctx, token, selector.Kind); listErr == nil && len(candidates) > 0 {
					return nil, nil, fmt.Errorf(
						"read verification %s/%s: %w; available %s values include: %s",
						selector.Kind, selector.ID, err, selector.Kind, strings.Join(candidates, ", "),
					)
				}
			}
			return nil, nil, fmt.Errorf("read verification %s/%s: %w", selector.Kind, selector.ID, err)
		}
		if len(projection) == 0 {
			return nil, nil, fmt.Errorf("verification %s/%s is empty", selector.Kind, selector.ID)
		}
		digest, err := migrationprotocol.ProjectionDigest(selector.Kind, selector.ID, projection)
		if err != nil {
			return nil, nil, fmt.Errorf("invalid verification projection %s/%s: %w", selector.Kind, selector.ID, err)
		}
		verification = append(verification, hav1alpha1.MigrationVerificationItem{
			Kind:           selector.Kind,
			ID:             selector.ID,
			ExpectedDigest: digest,
		})
	}
	if err := ValidateVerification(verification); err != nil {
		return nil, nil, err
	}
	return workload, FreezeVerification(verification), nil
}

func workloadGVK(kind string) schema.GroupVersionKind {
	return schema.GroupVersionKind{Group: "apps", Version: "v1", Kind: kind}
}

func ValidatePrepareInput(input PrepareInput) error {
	endpoint, err := url.Parse(input.SourceEndpoint)
	if err != nil || (endpoint.Scheme != "http" && endpoint.Scheme != "https") ||
		endpoint.Host == "" || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" {
		return fmt.Errorf("migration endpoint must be HTTP(S) without credentials, query, or fragment")
	}
	if strings.TrimSpace(input.OperationNamespace) == "" || strings.TrimSpace(input.SourceWorkloadNamespace) == "" ||
		input.OperationNamespace != input.SourceWorkloadNamespace {
		return fmt.Errorf("source workload must be in the migration namespace")
	}
	if input.SourceWorkload == nil ||
		(input.SourceWorkload.Kind != "Deployment" && input.SourceWorkload.Kind != "StatefulSet") ||
		strings.TrimSpace(input.SourceWorkload.Name) == "" || strings.TrimSpace(input.SourceWorkload.UID) == "" {
		return fmt.Errorf("source workload requires an immutable Deployment or StatefulSet identity")
	}
	if err := validateDistinctSecrets(input.SourceTokenSecretRef, input.RecoveryKeySecretRef); err != nil {
		return err
	}
	if len(input.Verification) == 0 || len(input.Verification) > 256 {
		return fmt.Errorf("verification must contain 1 to 256 items")
	}
	return ValidateVerification(input.Verification)
}

func ValidateVerification(items []hav1alpha1.MigrationVerificationItem) error {
	if len(items) == 0 || len(items) > 256 {
		return fmt.Errorf("verification must contain 1 to 256 items")
	}
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		if item.Kind != "EntityRegistryIdentity" && item.Kind != "IntegrationEntryIdentity" && item.Kind != "TodoItems" {
			return fmt.Errorf("unsupported verification kind")
		}
		if strings.TrimSpace(item.ID) == "" || !migrationprotocol.ValidDigest(item.ExpectedDigest) {
			return fmt.Errorf("invalid verification item")
		}
		key := item.Kind + "\x00" + item.ID
		if _, exists := seen[key]; exists {
			return fmt.Errorf("duplicate verification item")
		}
		seen[key] = struct{}{}
	}
	return nil
}

func validateVerificationSelectors(items []hav1alpha1.MigrationVerificationItem) error {
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		if item.Kind != "EntityRegistryIdentity" && item.Kind != "IntegrationEntryIdentity" && item.Kind != "TodoItems" {
			return fmt.Errorf("unsupported verification kind")
		}
		if strings.TrimSpace(item.ID) == "" || item.ExpectedDigest != "" {
			return fmt.Errorf("invalid verification item")
		}
		key := item.Kind + "\x00" + item.ID
		if _, exists := seen[key]; exists {
			return fmt.Errorf("duplicate verification item")
		}
		seen[key] = struct{}{}
	}
	return nil
}

func validateDistinctSecrets(source, recovery *SecretReference) error {
	for _, ref := range []*SecretReference{source, recovery} {
		if ref == nil || strings.TrimSpace(ref.Name) == "" || strings.TrimSpace(ref.Key) == "" ||
			strings.TrimSpace(ref.UID) == "" {
			return fmt.Errorf("credential secret requires immutable name, key, and UID")
		}
	}
	if source.Name == recovery.Name && source.Key == recovery.Key {
		return fmt.Errorf("source token and recovery key must use distinct Secret keys")
	}
	return nil
}

// FreezeVerification returns a deep copy to make an accepted set immune to
// later caller mutation.
func FreezeVerification(items []hav1alpha1.MigrationVerificationItem) []hav1alpha1.MigrationVerificationItem {
	return append([]hav1alpha1.MigrationVerificationItem(nil), items...)
}

// ImmutableObjectIdentity verifies that the authoritative object is the one
// selected by the caller's reviewed input.
func ImmutableObjectIdentity(object metav1.Object, expectedName, expectedUID string) error {
	if object == nil || object.GetName() != expectedName || string(object.GetUID()) != expectedUID {
		return fmt.Errorf("authoritative object identity does not match reviewed input")
	}
	return nil
}
