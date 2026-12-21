/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package e2e

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
)

// TestHAAdmissionPolicy temporarily redirects the isolated release's webhook
// client port to an unavailable port and restores the configuration before it
// returns. It uses server-side dry-run only and never creates persistent objects.
func TestHAAdmissionPolicy(t *testing.T) {
	if os.Getenv("HA_POLICY_TEST") != "true" {
		t.Skip("set HA_POLICY_TEST=true for the isolated admission policy test")
	}
	target := haTestTarget{
		kubeconfig: os.Getenv("HA_KUBECONFIG"), context: os.Getenv("HA_CONTEXT"),
		namespace: os.Getenv("HA_NAMESPACE"),
	}
	release := os.Getenv("HA_RELEASE_A")
	if release == "" || !strings.HasPrefix(target.namespace, "ha-") {
		t.Fatal("explicit release and isolated ha- namespace required")
	}
	client, err := target.client()
	if err != nil {
		t.Fatal(err)
	}
	config := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(
		&clientcmd.ClientConfigLoadingRules{ExplicitPath: target.kubeconfig},
		&clientcmd.ConfigOverrides{CurrentContext: target.context},
	)
	restConfig, err := config.ClientConfig()
	if err != nil {
		t.Fatal(err)
	}
	dyn, err := dynamic.NewForConfig(restConfig)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	vwcName := release + "-homeassistant-operator-validating-webhook-configuration"
	original, err := client.AdmissionregistrationV1().ValidatingWebhookConfigurations().Get(ctx, vwcName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// Always restore from a fresh read: each update advances resourceVersion.
	defer func() {
		restoreCtx, restoreCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer restoreCancel()
		if err := restoreWebhookConfig(restoreCtx, client, vwcName, original); err != nil {
			t.Errorf("restore webhook configuration: %v", err)
		}
	}()
	current, err := client.AdmissionregistrationV1().ValidatingWebhookConfigurations().Get(ctx, vwcName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	migration := findHook(current, "vmigrationexecution.ha.homeassistant.io")
	general := findHook(current, "vhomeassistant-v1.kb.io")
	if migration == nil || general == nil {
		t.Fatal("expected general and migration execution webhooks are missing")
	}
	if migration.FailurePolicy == nil || string(*migration.FailurePolicy) != "Fail" {
		t.Fatal("migration execution hook must remain Fail")
	}
	if general.FailurePolicy == nil || string(*general.FailurePolicy) != "Fail" {
		t.Fatal("general hook must start with Fail in this strict scenario")
	}
	if err := expectInvalidRejected(ctx, t, dyn, target.namespace); err == nil {
		t.Fatal("invalid HomeAssistant was accepted while webhook was available")
	}
	t.Log("available webhook with Fail rejected invalid HomeAssistant")

	changed, err := client.AdmissionregistrationV1().ValidatingWebhookConfigurations().Get(ctx, vwcName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !setHookPort(changed, "vhomeassistant-v1.kb.io", 1) {
		t.Fatal("general webhook not found")
	}
	if _, err := client.AdmissionregistrationV1().ValidatingWebhookConfigurations().Update(ctx, changed, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := expectInvalidRejected(ctx, t, dyn, target.namespace); err == nil {
		t.Fatal("invalid HomeAssistant was accepted while Fail webhook was unavailable")
	}
	t.Log("unavailable webhook with Fail rejected invalid HomeAssistant")

	changed, err = client.AdmissionregistrationV1().ValidatingWebhookConfigurations().Get(ctx, vwcName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ignore := admissionregistrationv1.Ignore
	for i := range changed.Webhooks {
		if changed.Webhooks[i].Name == "vhomeassistant-v1.kb.io" {
			changed.Webhooks[i].FailurePolicy = &ignore
		}
	}
	if _, err := client.AdmissionregistrationV1().ValidatingWebhookConfigurations().Update(ctx, changed, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := expectInvalidRejected(ctx, t, dyn, target.namespace); err == nil {
		t.Log("unavailable webhook with Ignore accepted invalid HomeAssistant (not proof of validation)")
	} else {
		t.Fatalf("unavailable webhook with Ignore unexpectedly rejected: %v", err)
	}
	// Restore the strict base before testing the migration path.
	if err := restoreWebhookConfig(ctx, client, vwcName, original); err != nil {
		t.Fatal(err)
	}

	changed, err = client.AdmissionregistrationV1().ValidatingWebhookConfigurations().Get(ctx, vwcName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !setHookPort(changed, "vmigrationexecution.ha.homeassistant.io", 1) {
		t.Fatal("migration webhook not found")
	}
	if _, err := client.AdmissionregistrationV1().ValidatingWebhookConfigurations().Update(ctx, changed, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := expectMigrationRejected(ctx, client, target.namespace); err == nil {
		t.Fatal("migration execution hook allowed its request while unavailable despite Fail")
	}
	t.Log("unavailable migration execution webhook rejected labeled ConfigMap")
}

func restoreWebhookConfig(ctx context.Context, client kubernetes.Interface, name string, original *admissionregistrationv1.ValidatingWebhookConfiguration) error {
	current, err := client.AdmissionregistrationV1().ValidatingWebhookConfigurations().Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	current.Webhooks = append([]admissionregistrationv1.ValidatingWebhook(nil), original.Webhooks...)
	current.Annotations = original.Annotations
	_, err = client.AdmissionregistrationV1().ValidatingWebhookConfigurations().Update(ctx, current, metav1.UpdateOptions{})
	return err
}

func findHook(vwc *admissionregistrationv1.ValidatingWebhookConfiguration, name string) *admissionregistrationv1.ValidatingWebhook {
	for i := range vwc.Webhooks {
		if vwc.Webhooks[i].Name == name {
			return &vwc.Webhooks[i]
		}
	}
	return nil
}

func setHookPort(vwc *admissionregistrationv1.ValidatingWebhookConfiguration, name string, port int32) bool {
	hook := findHook(vwc, name)
	if hook == nil || hook.ClientConfig.Service == nil {
		return false
	}
	value := port
	hook.ClientConfig.Service.Port = &value
	return true
}

func expectInvalidRejected(ctx context.Context, t *testing.T, dyn dynamic.Interface, namespace string) error {
	t.Helper()
	obj := map[string]interface{}{
		"apiVersion": "ha.homeassistant.io/v1", "kind": "HomeAssistant",
		"metadata": map[string]interface{}{"name": "policy-probe", "namespace": namespace},
		"spec":     map[string]interface{}{"version": "stable", "scheduling": map[string]interface{}{"priorityClassName": "ha-test-nonexistent-priority-class"}},
	}
	_, err := dyn.Resource(schema.GroupVersionResource{Group: "ha.homeassistant.io", Version: "v1", Resource: "homeassistants"}).
		Namespace(namespace).Create(ctx, &unstructured.Unstructured{Object: obj}, metav1.CreateOptions{DryRun: []string{metav1.DryRunAll}})
	return err
}

func expectMigrationRejected(ctx context.Context, client kubernetes.Interface, namespace string) error {
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
		Name: "policy-probe", Namespace: namespace,
		Labels: map[string]string{"ha.homeassistant.io/migration-uid": "policy-test"},
	}}
	_, err := client.CoreV1().ConfigMaps(namespace).Create(ctx, cm, metav1.CreateOptions{DryRun: []string{metav1.DryRunAll}})
	return err
}

// TestHAAdmissionNetworkPolicy checks an explicitly prepared topology where
// the chart NetworkPolicies already exist. It asserts that admission still
// works; failure means the topology blocks API server calls to webhooks.
func TestHAAdmissionNetworkPolicy(t *testing.T) {
	if os.Getenv("HA_NETPOL_TEST") != "true" {
		t.Skip("set HA_NETPOL_TEST=true only when chart NetworkPolicies are applied on the isolated cluster")
	}
	target := haTestTarget{
		kubeconfig: os.Getenv("HA_KUBECONFIG"), context: os.Getenv("HA_CONTEXT"),
		namespace: os.Getenv("HA_NAMESPACE"),
	}
	client, err := target.client()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	policies, err := client.NetworkingV1().NetworkPolicies(target.namespace).List(ctx, metav1.ListOptions{})
	if err != nil || len(policies.Items) == 0 {
		t.Fatalf("requires pre-applied chart NetworkPolicies: %v", err)
	}
	verifyHAAdmission(t, target, os.Getenv("HA_RELEASE_A"))
}
