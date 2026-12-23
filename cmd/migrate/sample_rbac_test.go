package main

import (
	"os"
	"testing"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/util/yaml"
)

func TestSampleCLIRBACProvidesImportAndSourceReads(t *testing.T) {
	f, err := os.Open("../../config/samples/migration/cli-rbac.yaml")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := f.Close(); closeErr != nil {
			t.Errorf("close sample RBAC: %v", closeErr)
		}
	})
	decoder := yaml.NewYAMLOrJSONDecoder(f, 4096)
	var account corev1.ServiceAccount
	var role rbacv1.Role
	var binding rbacv1.RoleBinding
	for _, obj := range []any{&account, &role, &binding} {
		if err := decoder.Decode(obj); err != nil {
			t.Fatal(err)
		}
	}
	if binding.RoleRef.Kind != "Role" || binding.RoleRef.Name != role.Name || len(binding.Subjects) != 1 ||
		binding.Subjects[0].Name != account.Name || binding.Subjects[0].Namespace != role.Namespace {
		t.Fatal("sample RoleBinding does not bind the dedicated CLI account")
	}
	if account.Name != "migration-cli" {
		t.Fatalf("sample ServiceAccount = %q, want the operator default migration-cli", account.Name)
	}
	has := func(group, resource, verb string) bool {
		for _, rule := range role.Rules {
			for _, g := range rule.APIGroups {
				for _, r := range rule.Resources {
					for _, v := range rule.Verbs {
						if g == group && r == resource && v == verb {
							return true
						}
					}
				}
			}
		}
		return false
	}
	for _, required := range [][3]string{
		{"ha.homeassistant.io", "homeassistantfloors", "create"},
		{"ha.homeassistant.io", "homeassistantfloors", "get"},
		{"apps", "deployments", "get"},
		{"apps", "statefulsets", "get"},
		{"", "pods", "list"},
		{"", "persistentvolumeclaims", "get"},
		{"", "configmaps", "create"},
	} {
		if !has(required[0], required[1], required[2]) {
			t.Errorf("missing %s %s/%s", required[2], required[0], required[1])
		}
	}
	if has("", "secrets", "list") || has("", "pods/exec", "create") || has("", "persistentvolumes", "get") {
		t.Fatal("sample grants an unnecessary or ineffective Role permission")
	}
	foundTargetSecret := false
	for _, rule := range role.Rules {
		for _, name := range rule.ResourceNames {
			if name == "<target-verification-secret>" {
				foundTargetSecret = true
			}
		}
	}
	if !foundTargetSecret || !has("", "secrets", "get") {
		t.Fatal("sample must allow reading the independently pinned target verification Secret")
	}
}

func TestSampleWorkerRBACUsesSingleNamedAccountAndScopedSecrets(t *testing.T) {
	f, err := os.Open("../../config/samples/migration/worker-rbac.yaml")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	decoder := yaml.NewYAMLOrJSONDecoder(f, 4096)
	var account corev1.ServiceAccount
	var role rbacv1.Role
	var binding rbacv1.RoleBinding
	for _, obj := range []any{&account, &role, &binding} {
		if err := decoder.Decode(obj); err != nil {
			t.Fatal(err)
		}
	}
	if account.Name != "migration-worker" || binding.RoleRef.Name != role.Name ||
		len(binding.Subjects) != 1 || binding.Subjects[0].Name != account.Name {
		t.Fatal("worker sample does not bind the configured single service account")
	}
	for _, rule := range role.Rules {
		for _, resource := range rule.Resources {
			if resource == "secrets" {
				if len(rule.ResourceNames) != 2 || len(rule.Verbs) != 1 || rule.Verbs[0] != "get" {
					t.Fatal("worker Secret access is not limited to two named credentials")
				}
				return
			}
		}
	}
	t.Fatal("worker Secret access is missing")
}

func TestSampleWorkerRBACCanReadOnlyNamedTarget(t *testing.T) {
	f, err := os.Open("../../config/samples/migration/worker-rbac.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	decoder := yaml.NewYAMLOrJSONDecoder(f, 4096)
	var account corev1.ServiceAccount
	var role rbacv1.Role
	if err := decoder.Decode(&account); err != nil {
		t.Fatal(err)
	}
	if err := decoder.Decode(&role); err != nil {
		t.Fatal(err)
	}
	for _, rule := range role.Rules {
		if len(rule.Resources) == 1 && rule.Resources[0] == "homeassistants" {
			if len(rule.ResourceNames) != 1 || rule.ResourceNames[0] != "<TARGET-HOME-ASSISTANT>" || len(rule.Verbs) != 1 || rule.Verbs[0] != "get" {
				t.Fatalf("target read is not scoped: %#v", rule)
			}
			return
		}
	}
	t.Fatal("worker sample cannot re-read the named target")
}
