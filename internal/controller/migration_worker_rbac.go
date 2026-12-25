package controller

import (
	"context"
	"fmt"
	"reflect"

	ha "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/migration"
	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
)

// EnsureMigrationWorkerRBAC creates an owned, least-privilege identity for a
// single stage. Existing objects must be owned by this migration and identical;
// collisions are refused rather than adopted. It remains a qualification
// primitive for the isolated worker E2E; the trusted-homelab profile uses one
// worker ServiceAccount configured by the operator.
func EnsureMigrationWorkerRBAC(ctx context.Context, kube client.Client, scheme *runtime.Scheme, op *ha.HomeAssistantMigration, request ha.MigrationExecutionRequest, name string) error {
	if kube == nil || scheme == nil || op == nil || request.Stage == "" {
		return fmt.Errorf("migration worker RBAC inputs invalid")
	}
	var sa *corev1.ServiceAccount
	var role *rbacv1.Role
	var binding *rbacv1.RoleBinding
	var err error
	switch request.Stage {
	case "upload", "restore":
		sa, role, binding, err = BuildOnboardingWorkerRBAC(scheme, op, request, name)
		if err != nil {
			return err
		}
	case "backup":
		sa, role, binding, err = BuildBackupWorkerRBAC(scheme, op, request, name)
		if err != nil {
			return err
		}
	default:
		return fmt.Errorf("unsupported migration worker stage")
	}
	for _, object := range []client.Object{sa, role, binding} {
		if err := createOwnedOrVerify(ctx, kube, op, object); err != nil {
			return err
		}
	}
	return nil
}

func BuildBackupWorkerRBAC(scheme *runtime.Scheme, op *ha.HomeAssistantMigration, request ha.MigrationExecutionRequest, name string) (*corev1.ServiceAccount, *rbacv1.Role, *rbacv1.RoleBinding, error) {
	if scheme == nil || op == nil || request.Stage != "backup" || request.OperationUID != string(op.UID) || request.SourceToken == nil || request.RecoveryKey == nil || op.Namespace == "" || op.Spec.CancelRequested {
		return nil, nil, nil, fmt.Errorf("backup worker RBAC inputs invalid")
	}
	if op.Spec.RetryOf != nil && (len(validation.IsDNS1123Subdomain(op.Spec.RetryOf.Name)) != 0 ||
		op.Spec.RetryOf.Name == op.Name || op.Spec.RetryOf.UID == "" || op.Spec.RetryOf.UID == string(op.UID) ||
		!migrationprotocol.ValidDigest(op.Spec.RetryOf.RequestID)) {
		return nil, nil, nil, fmt.Errorf("backup worker retry identity invalid")
	}
	sa := &corev1.ServiceAccount{}
	role := &rbacv1.Role{}
	binding := &rbacv1.RoleBinding{}
	for _, object := range []client.Object{sa, role, binding} {
		object.SetName(name)
		object.SetNamespace(op.Namespace)
		if err := controllerutil.SetControllerReference(op, object, scheme); err != nil {
			return nil, nil, nil, err
		}
	}
	role.Rules = []rbacv1.PolicyRule{
		{APIGroups: []string{ha.GroupVersion.Group}, Resources: []string{"homeassistantmigrations"}, ResourceNames: []string{op.Name}, Verbs: []string{"get", "update"}},
		{APIGroups: []string{""}, Resources: []string{"secrets"}, ResourceNames: []string{request.SourceToken.Name, request.RecoveryKey.Name}, Verbs: []string{"get"}},
		{APIGroups: []string{""}, Resources: []string{"persistentvolumeclaims"}, ResourceNames: []string{op.Spec.ArchiveStorage.PVCName}, Verbs: []string{"get"}},
		{APIGroups: []string{""}, Resources: []string{"configmaps"}, Verbs: []string{"create"}},
		{APIGroups: []string{""}, Resources: []string{"configmaps"}, ResourceNames: []string{migration.WorkerReceiptName(request.RequestID)}, Verbs: []string{"get", "update"}},
	}
	if op.Spec.RetryOf != nil {
		role.Rules = append(role.Rules, rbacv1.PolicyRule{APIGroups: []string{ha.GroupVersion.Group}, Resources: []string{"homeassistantmigrations"}, ResourceNames: []string{op.Spec.RetryOf.Name}, Verbs: []string{"get"}})
	}
	binding.RoleRef = rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: name}
	binding.Subjects = []rbacv1.Subject{{Kind: "ServiceAccount", Name: name, Namespace: op.Namespace}}
	return sa, role, binding, nil
}

func createOwnedOrVerify(ctx context.Context, kube client.Client, op *ha.HomeAssistantMigration, wanted client.Object) error {
	current := wanted.DeepCopyObject().(client.Object)
	err := kube.Get(ctx, client.ObjectKeyFromObject(wanted), current)
	if client.IgnoreNotFound(err) == nil && err != nil {
		return kube.Create(ctx, wanted)
	}
	if err != nil {
		return err
	}
	if !metav1.IsControlledBy(current, op) || !reflect.DeepEqual(current.GetOwnerReferences(), wanted.GetOwnerReferences()) {
		return fmt.Errorf("migration worker RBAC collision: %s", wanted.GetName())
	}
	switch actual := current.(type) {
	case *rbacv1.Role:
		if !reflect.DeepEqual(actual.Rules, wanted.(*rbacv1.Role).Rules) {
			return fmt.Errorf("migration worker RBAC role differs: %s", wanted.GetName())
		}
	case *rbacv1.RoleBinding:
		expected := wanted.(*rbacv1.RoleBinding)
		if !reflect.DeepEqual(actual.RoleRef, expected.RoleRef) || !reflect.DeepEqual(actual.Subjects, expected.Subjects) {
			return fmt.Errorf("migration worker RBAC binding differs: %s", wanted.GetName())
		}
	}
	return nil
}
