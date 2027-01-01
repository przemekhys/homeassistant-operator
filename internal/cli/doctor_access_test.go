package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
)

func assertUnknownAndProblemNextSteps(t *testing.T, checks []CheckResult) {
	t.Helper()
	for _, check := range checks {
		if check.State == CheckProblem || check.State == CheckUnknown {
			if check.Reason == "" || check.NextStep == "" {
				t.Fatalf("check %+v must include reason and next step", check)
			}
		}
	}
}

func TestCheckPermissions(t *testing.T) {
	home := testHome()
	ctx := context.Background()
	apiAllow := &APIClient{Reader: newTestReader(t), Auth: allowAllAuth}
	result := checkPermissions(ctx, apiAllow, "test", home)
	if result.State != CheckOK || len(result.Checks) == 0 {
		t.Fatalf("allow all result = %+v", result)
	}
	apiDeny := &APIClient{Reader: newTestReader(t), Auth: authFunc(func(_ context.Context, verb, _ string, resource, _, _ string) (bool, error) {
		if verb == "get" && resource == "homeassistants" {
			return false, nil
		}
		return true, nil
	})}
	result = checkPermissions(ctx, apiDeny, "test", home)
	if result.State != CheckProblem {
		t.Fatalf("denied result = %+v", result)
	}
	assertUnknownAndProblemNextSteps(t, result.Checks)
	if !strings.Contains(result.Checks[0].Reason, "missing permission") {
		t.Fatalf("reason = %q", result.Checks[0].Reason)
	}
	apiError := &APIClient{Reader: newTestReader(t), Auth: authFunc(func(context.Context, string, string, string, string, string) (bool, error) {
		return false, apierrors.NewForbidden(schema.GroupResource{Resource: "selfsubjectaccessreviews"}, "", errors.New("denied"))
	})}
	result = checkPermissions(ctx, apiError, "test", home)
	if result.State != CheckUnknown {
		t.Fatalf("forbidden auth result = %+v", result)
	}
	assertUnknownAndProblemNextSteps(t, result.Checks)
	result = checkPermissions(ctx, &APIClient{Reader: newTestReader(t)}, "test", home)
	if result.State != CheckUnknown {
		t.Fatalf("nil auth result = %+v", result)
	}
}

type forbiddenConfigListReader struct{ client.Reader }

func (r forbiddenConfigListReader) List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
	if _, ok := list.(*hav1.HomeAssistantConfigurationList); ok {
		return apierrors.NewForbidden(schema.GroupResource{Resource: "homeassistantconfigurations"}, "", errors.New("denied"))
	}
	return r.Reader.List(ctx, list, opts...)
}

func TestCheckDependencies(t *testing.T) {
	ctx := context.Background()
	home := testHome()
	apiMissing := &APIClient{Reader: newTestReader(t), Auth: allowAllAuth}
	result := checkDependencies(ctx, apiMissing, "test", home)
	if result.State != CheckProblem {
		t.Fatalf("missing config result = %+v", result)
	}
	assertUnknownAndProblemNextSteps(t, result.Checks)

	config := &hav1.HomeAssistantConfiguration{
		ObjectMeta: metav1.ObjectMeta{Name: "cfg", Namespace: "test", Generation: 1},
		Spec:       hav1.HomeAssistantConfigurationSpec{HomeAssistantRef: hav1.HomeAssistantReference{Name: "home"}},
		Status: hav1.HomeAssistantConfigurationStatus{
			ObservedGeneration: 1,
			Conditions:         []metav1.Condition{{Type: "Ready", Status: metav1.ConditionTrue, Reason: "ConfigurationGenerated", ObservedGeneration: 1}},
		},
	}
	apiReady := &APIClient{Reader: newTestReader(t, config), Auth: allowAllAuth}
	result = checkDependencies(ctx, apiReady, "test", home)
	if result.State != CheckOK {
		t.Fatalf("ready config result = %+v", result)
	}
	config.Status.Conditions[0].Status = metav1.ConditionFalse
	config.Status.Conditions[0].Reason = "InvalidConfiguration"
	apiNotReady := &APIClient{Reader: newTestReader(t, config), Auth: allowAllAuth}
	result = checkDependencies(ctx, apiNotReady, "test", home)
	if result.State != CheckProblem {
		t.Fatalf("not ready config result = %+v", result)
	}
	assertUnknownAndProblemNextSteps(t, result.Checks)

	apiForbidden := &APIClient{Reader: forbiddenConfigListReader{Reader: newTestReader(t)}, Auth: allowAllAuth}
	result = checkDependencies(ctx, apiForbidden, "test", home)
	if result.State != CheckUnknown {
		t.Fatalf("forbidden list result = %+v", result)
	}
	assertUnknownAndProblemNextSteps(t, result.Checks)
}

type forbiddenSecretReader struct {
	client.Reader
	name string
}

func (r forbiddenSecretReader) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	if _, ok := obj.(*corev1.Secret); ok && key.Name == r.name {
		return apierrors.NewForbidden(schema.GroupResource{Resource: "secrets"}, key.Name, errors.New("denied"))
	}
	return r.Reader.Get(ctx, key, obj, opts...)
}

func TestCheckSecrets(t *testing.T) {
	ctx := context.Background()
	base := testHome()
	base.Spec.SecretsFrom = &hav1.SecretReference{Name: "missing-secret"}
	api := &APIClient{Reader: newTestReader(t), Auth: allowAllAuth}
	result := checkSecrets(ctx, api, "test", base)
	if result.State != CheckProblem {
		t.Fatalf("missing secret result = %+v", result)
	}
	assertUnknownAndProblemNextSteps(t, result.Checks)
	if !strings.Contains(result.Checks[0].Reason, "missing") {
		t.Fatalf("reason = %q", result.Checks[0].Reason)
	}

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "required", Namespace: "test"},
		Data:       map[string][]byte{"secrets.yaml": []byte("supersecret-value")},
	}
	home := testHome()
	home.Spec.SecretsFrom = &hav1.SecretReference{Name: "required"}
	reader := newTestReader(t, secret)
	result = checkSecrets(ctx, &APIClient{Reader: reader, Auth: allowAllAuth}, "test", home)
	if result.State != CheckOK {
		t.Fatalf("present secret result = %+v", result)
	}
	var report DoctorReport
	report.Categories = []CategoryResult{result}
	var out bytes.Buffer
	if err := WriteDoctor(&out, &report); err != nil {
		t.Fatal(err)
	}
	for _, result := range result.Checks {
		if strings.Contains(result.Reason, "supersecret-value") || strings.Contains(strings.Join(result.Evidence, " "), "supersecret-value") {
			t.Fatal("secret value leaked into check result")
		}
	}
	if strings.Contains(out.String(), "supersecret-value") {
		t.Fatal("secret value leaked into doctor output")
	}

	homeMissingKey := testHome()
	homeMissingKey.Spec.SecretsFrom = &hav1.SecretReference{Name: "required"}
	secretMissingKey := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "required", Namespace: "test"}, Data: map[string][]byte{"other": []byte("v")}}
	result = checkSecrets(ctx, &APIClient{Reader: newTestReader(t, secretMissingKey), Auth: allowAllAuth}, "test", homeMissingKey)
	if result.State != CheckProblem || !strings.Contains(result.Checks[0].Reason, "missing required key") {
		t.Fatalf("missing key result = %+v", result)
	}

	apiForbidden := &APIClient{Reader: forbiddenSecretReader{Reader: newTestReader(t, secret), name: "required"}, Auth: allowAllAuth}
	result = checkSecrets(ctx, apiForbidden, "test", home)
	if result.State != CheckUnknown {
		t.Fatalf("forbidden secret result = %+v", result)
	}
	assertUnknownAndProblemNextSteps(t, result.Checks)

	homeWithSecretCR := testHome()
	secretCR := &hav1.HomeAssistantSecrets{
		ObjectMeta: metav1.ObjectMeta{Name: "refs", Namespace: "test"},
		Spec: hav1.HomeAssistantSecretsSpec{
			HomeAssistantRef: hav1.HomeAssistantReference{Name: "home"},
			SecretRefs:       []hav1.SecretKeyReference{{Name: "from-cr", Keys: []string{"password"}}},
		},
	}
	result = checkSecrets(ctx, &APIClient{Reader: newTestReader(t, secretCR), Auth: allowAllAuth}, "test", homeWithSecretCR)
	if result.State != CheckProblem || !strings.Contains(result.Checks[0].Reason, "from-cr") {
		t.Fatalf("HomeAssistantSecrets reference result = %+v", result)
	}
}

func TestCheckConnectivity(t *testing.T) {
	home := testHome()
	result := checkConnectivity(home)
	if result.State != CheckOK {
		t.Fatalf("ready connectivity = %+v", result)
	}

	notReady := testHome()
	notReady.Status.Ready = false
	notReady.Status.Conditions[0].Status = metav1.ConditionFalse
	notReady.Status.Conditions[0].Reason = "StatefulSetNotReady"
	result = checkConnectivity(notReady)
	if result.State != CheckProblem {
		t.Fatalf("not ready connectivity = %+v", result)
	}
	assertUnknownAndProblemNextSteps(t, result.Checks)

	stale := testHome()
	stale.Status.ObservedGeneration = 1
	result = checkConnectivity(stale)
	if result.State != CheckUnknown {
		t.Fatalf("stale connectivity = %+v", result)
	}

	integrationsDown := testHome()
	integrationsDown.Status.Conditions = append(integrationsDown.Status.Conditions, metav1.Condition{
		Type: "IntegrationsReady", Status: metav1.ConditionFalse, Reason: "DeclaredIntegrationNotRunning", Message: "mqtt", ObservedGeneration: 2,
	})
	result = checkConnectivity(integrationsDown)
	if result.State != CheckProblem {
		t.Fatalf("integration connectivity = %+v", result)
	}
}
