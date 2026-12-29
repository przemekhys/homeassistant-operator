/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package e2e

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	admissionv1 "k8s.io/api/admission/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/clientcmd"
)

func TestHAAdmission(t *testing.T) {
	if os.Getenv("HA_ADMISSION_TEST") != "true" {
		t.Skip("set HA_ADMISSION_TEST=true for the isolated admission test")
	}
	target := haTestTarget{kubeconfig: os.Getenv("HA_KUBECONFIG"), context: os.Getenv("HA_CONTEXT"), namespace: os.Getenv("HA_NAMESPACE")}
	verifyHAAdmission(t, target, os.Getenv("HA_RELEASE_A"))
}

// verifyHAAdmission checks API-server admission and every ready endpoint using
// the configured CA and service DNS. It never writes a persistent test object.
func verifyHAAdmission(t *testing.T, target haTestTarget, release string) {
	t.Helper()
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
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	vwcName := release + "-homeassistant-operator-validating-webhook-configuration"
	vwc, err := client.AdmissionregistrationV1().ValidatingWebhookConfigurations().Get(ctx, vwcName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var ca []byte
	var service string
	for _, hook := range vwc.Webhooks {
		if hook.Name == "vhomeassistant-v1.kb.io" && hook.ClientConfig.Service != nil {
			if hook.FailurePolicy == nil || string(*hook.FailurePolicy) != "Fail" {
				t.Fatal("strict test requires general webhook failurePolicy Fail")
			}
			ca = hook.ClientConfig.CABundle
			service = hook.ClientConfig.Service.Name
		}
	}
	roots := x509.NewCertPool()
	if service == "" || !roots.AppendCertsFromPEM(ca) {
		t.Fatal("webhook service or trusted CA missing")
	}
	valid := map[string]interface{}{
		"apiVersion": "ha.homeassistant.io/v1", "kind": "HomeAssistant",
		"metadata": map[string]interface{}{"name": "admission-probe", "namespace": target.namespace},
		"spec":     map[string]interface{}{"version": "stable"},
	}
	invalid := (&unstructured.Unstructured{Object: valid}).DeepCopy().Object
	if err := unstructured.SetNestedField(invalid, "ha-test-nonexistent-priority-class", "spec", "scheduling", "priorityClassName"); err != nil {
		t.Fatal(err)
	}
	resources := dyn.Resource(schema.GroupVersionResource{Group: "ha.homeassistant.io", Version: "v1", Resource: "homeassistants"}).Namespace(target.namespace)
	for _, tc := range []struct {
		name  string
		obj   map[string]interface{}
		valid bool
	}{{"valid", valid, true}, {"invalid", invalid, false}} {
		_, err := resources.Create(ctx, &unstructured.Unstructured{Object: tc.obj}, metav1.CreateOptions{DryRun: []string{metav1.DryRunAll}})
		if tc.valid && err != nil {
			t.Fatalf("API-server valid request: %v", err)
		}
		if !tc.valid && (err == nil || !strings.Contains(err.Error(), "vhomeassistant-v1.kb.io") || !strings.Contains(err.Error(), "priorityClassName")) {
			t.Fatalf("API-server invalid request was not rejected by expected webhook: %v", err)
		}
	}
	selector := "app.kubernetes.io/instance=" + release + ",control-plane=controller-manager"
	pods, err := haPods(ctx, client, target.namespace, selector)
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, pod := range pods.Items {
		ready := false
		for _, condition := range pod.Status.Conditions {
			ready = ready || (string(condition.Type) == "Ready" && condition.Status == "True")
		}
		if !ready || pod.DeletionTimestamp != nil {
			continue
		}
		webhookPort, err := haWebhookPort(&pod)
		if err != nil {
			t.Fatalf("resolve webhook port for pod %s: %v", pod.Name, err)
		}
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := listener.Addr().(*net.TCPAddr).Port
		_ = listener.Close()
		cmd := exec.CommandContext(ctx, "kubectl", "--kubeconfig", target.kubeconfig, "--context", target.context,
			"-n", target.namespace, "port-forward", "pod/"+pod.Name, fmt.Sprintf("%d:%d", port, webhookPort))
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}()
		err = wait.PollUntilContextTimeout(ctx, 100*time.Millisecond, 10*time.Second, true, func(context.Context) (bool, error) {
			conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), time.Second)
			if err != nil {
				return false, nil
			}
			_ = conn.Close()
			return true, nil
		})
		if err != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			t.Fatal(err)
		}
		transport := &http.Transport{TLSClientConfig: &tls.Config{
			RootCAs: roots, ServerName: service + "." + target.namespace + ".svc", MinVersion: tls.VersionTLS12,
		}}
		httpClient := &http.Client{Transport: transport, Timeout: 10 * time.Second}
		for _, tc := range []struct {
			obj   map[string]interface{}
			valid bool
		}{{valid, true}, {invalid, false}} {
			raw, err := json.Marshal(tc.obj)
			if err != nil {
				t.Fatal(err)
			}
			review := admissionv1.AdmissionReview{TypeMeta: metav1.TypeMeta{APIVersion: "admission.k8s.io/v1", Kind: "AdmissionReview"},
				Request: &admissionv1.AdmissionRequest{UID: types.UID("ha-admission-test"), Kind: metav1.GroupVersionKind{Group: "ha.homeassistant.io", Version: "v1", Kind: "HomeAssistant"},
					Resource:  metav1.GroupVersionResource{Group: "ha.homeassistant.io", Version: "v1", Resource: "homeassistants"},
					Namespace: target.namespace, Name: "admission-probe", Operation: admissionv1.Create, Object: runtime.RawExtension{Raw: raw}}}
			body, err := json.Marshal(review)
			if err != nil {
				t.Fatal(err)
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, fmt.Sprintf("https://127.0.0.1:%d/validate-ha-homeassistant-io-v1-homeassistant", port), bytes.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", "application/json")
			resp, err := httpClient.Do(req)
			if err != nil {
				t.Fatalf("pod %s TLS/admission: %v", pod.Name, err)
			}
			data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			_ = resp.Body.Close()
			if err != nil || resp.StatusCode != http.StatusOK {
				t.Fatalf("pod %s admission HTTP %d: %v", pod.Name, resp.StatusCode, err)
			}
			var result admissionv1.AdmissionReview
			if err := json.Unmarshal(data, &result); err != nil || result.Response == nil || result.Response.UID != review.Request.UID || result.Response.Allowed != tc.valid {
				t.Fatalf("pod %s admission result did not match expected %v: %v", pod.Name, tc.valid, err)
			}
			if !tc.valid && (result.Response.Result == nil || !strings.Contains(result.Response.Result.Message, "priorityClassName")) {
				t.Fatalf("pod %s did not reject for expected reason", pod.Name)
			}
		}
		transport.CloseIdleConnections()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		checked++
		t.Logf("verified CA, valid and invalid AdmissionReview on %s", pod.Name)
	}
	if checked < 2 {
		t.Fatalf("need at least two ready replicas; got %d", checked)
	}
}
