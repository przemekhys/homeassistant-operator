package controller

import (
	"context"
	"reflect"
	"testing"

	ha "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/migration"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func TestBackupWorkerRBACBindsAcceptedRequest(t *testing.T) {
	ctx := context.Background()
	kube, op := requestTestObjects(t)
	r, err := acceptBackupRequest(ctx, kube, kube, op)
	if err != nil {
		t.Fatal(err)
	}
	if err := kube.Get(ctx, client.ObjectKeyFromObject(op), op); err != nil {
		t.Fatal(err)
	}
	if err := rbacv1.AddToScheme(kube.Scheme()); err != nil {
		t.Fatal(err)
	}
	sa, role, binding, err := BuildBackupWorkerRBAC(kube.Scheme(), op, *r, "worker")
	if err != nil {
		t.Fatal(err)
	}
	for _, obj := range []metav1.Object{sa, role, binding} {
		if owner := metav1.GetControllerOf(obj); owner == nil || owner.UID != op.UID {
			t.Fatal("missing operation owner")
		}
	}
	if binding.RoleRef.Name != role.Name || len(binding.Subjects) != 1 || binding.Subjects[0].Name != sa.Name || binding.Subjects[0].Namespace != op.Namespace {
		t.Fatal("binding is not scoped")
	}
	receiptRead := false
	for _, rule := range role.Rules {
		for _, resource := range rule.Resources {
			if resource == "secrets" && (!reflect.DeepEqual(rule.Verbs, []string{"get"}) || len(rule.ResourceNames) == 0) {
				t.Fatal("unscoped secret access")
			}
			if resource == "secrets" && !reflect.DeepEqual(map[string]struct{}{
				r.SourceToken.Name: {},
				r.RecoveryKey.Name: {},
			}, stringSet(rule.ResourceNames)) {
				t.Fatal("secret access is not exactly pinned")
			}
			if resource == "configmaps" && containsName(rule.Verbs, "update") && !reflect.DeepEqual(rule.ResourceNames, []string{migration.WorkerReceiptName(r.RequestID)}) {
				t.Fatal("worker can update other configmaps")
			}
			if resource == "configmaps" && containsName(rule.Verbs, "get") && reflect.DeepEqual(rule.ResourceNames, []string{migration.WorkerReceiptName(r.RequestID)}) {
				receiptRead = true
			}
		}
	}
	if !receiptRead {
		t.Fatal("worker cannot read its own dispatch receipt")
	}
	if err := createOwnedOrVerify(ctx, kube, op, role); err != nil {
		t.Fatal(err)
	}
	if err := createOwnedOrVerify(ctx, kube, op, role); err != nil {
		t.Fatalf("identical owned role rejected: %v", err)
	}
	existing := &rbacv1.Role{}
	if err := kube.Get(ctx, client.ObjectKeyFromObject(role), existing); err != nil {
		t.Fatal(err)
	}
	existing.Rules = append(existing.Rules, rbacv1.PolicyRule{Verbs: []string{"*"}, Resources: []string{"secrets"}})
	if err := kube.Update(ctx, existing); err != nil {
		t.Fatal(err)
	}
	if err := createOwnedOrVerify(ctx, kube, op, role); err == nil {
		t.Fatal("owned role with altered permissions accepted")
	}
	foreign := *r
	foreign.OperationUID = "foreign"
	if _, _, _, err := BuildBackupWorkerRBAC(kube.Scheme(), op, foreign, "worker"); err == nil {
		t.Fatal("foreign request accepted")
	}
	cancelled := op.DeepCopy()
	cancelled.Spec.CancelRequested = true
	if _, _, _, err := BuildBackupWorkerRBAC(kube.Scheme(), cancelled, *r, "worker"); err == nil {
		t.Fatal("cancelled operation granted worker access")
	}
}

func TestRetryWorkerMayOnlyReadNamedOriginalOperation(t *testing.T) {
	ctx := context.Background()
	kube, op := requestTestObjects(t)
	r, err := acceptBackupRequest(ctx, kube, kube, op)
	if err != nil {
		t.Fatal(err)
	}
	if err := kube.Get(ctx, client.ObjectKeyFromObject(op), op); err != nil {
		t.Fatal(err)
	}
	if err := rbacv1.AddToScheme(kube.Scheme()); err != nil {
		t.Fatal(err)
	}
	op.Spec.RetryOf = &ha.MigrationRetryOrigin{Name: "original", UID: "original-uid", RequestID: r.RequestID}
	_, role, _, err := BuildBackupWorkerRBAC(kube.Scheme(), op, *r, "worker")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, rule := range role.Rules {
		if containsName(rule.Resources, "homeassistantmigrations") && containsName(rule.ResourceNames, "original") {
			if !reflect.DeepEqual(rule.Verbs, []string{"get"}) || len(rule.ResourceNames) != 1 {
				t.Fatal("original operation permissions are broader than read-only")
			}
			found = true
		}
	}
	if !found {
		t.Fatal("retry worker cannot read its bound original operation")
	}
}

func containsName(names []string, name string) bool {
	for _, candidate := range names {
		if candidate == name {
			return true
		}
	}
	return false
}

func stringSet(values []string) map[string]struct{} {
	set := make(map[string]struct{}, len(values))
	for _, value := range values {
		set[value] = struct{}{}
	}
	return set
}
