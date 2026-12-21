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
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
)

// TestHAWebhookCertificates runs against an explicit, disposable k3d cluster
// and an already installed isolated release. It mutates only that release's
// webhook Secret and restarts pods.
func TestHAWebhookCertificates(t *testing.T) {
	if os.Getenv("HA_CERT_TEST") != "true" {
		t.Skip("set HA_CERT_TEST=true for the isolated certificate rotation test")
	}
	target := haTestTarget{
		kubeconfig: os.Getenv("HA_KUBECONFIG"), context: os.Getenv("HA_CONTEXT"),
		namespace: os.Getenv("HA_NAMESPACE"), disruptive: os.Getenv("HA_DISRUPTIVE") == "true",
	}
	if err := target.requireDisruption(); err != nil {
		t.Fatal(err)
	}
	cluster := os.Getenv("HA_K3D_CLUSTER")
	release := os.Getenv("HA_RELEASE_A")
	if cluster == "" || target.context != "k3d-"+cluster || release == "" || !strings.HasPrefix(target.namespace, "ha-") {
		t.Fatal("explicit disposable k3d cluster, matching context, release and ha- namespace required")
	}
	provider := os.Getenv("HA_CERT_PROVIDER")
	if provider == "" {
		provider = "self-managed"
	}
	runHACertificateScenario(t, target, release, provider)
}

// TestHAWebhookCertificateColdStart installs a fresh release in a new namespace,
// so no serving Secret or webhook CA exists before the operator starts.
func TestHAWebhookCertificateColdStart(t *testing.T) {
	if os.Getenv("HA_COLD_START_TEST") != "true" {
		t.Skip("set HA_COLD_START_TEST=true for the isolated certificate cold-start test")
	}
	target := haTestTarget{
		kubeconfig: os.Getenv("HA_KUBECONFIG"), context: os.Getenv("HA_CONTEXT"),
		namespace: os.Getenv("HA_NAMESPACE"), disruptive: os.Getenv("HA_DISRUPTIVE") == "true",
	}
	if err := target.requireDisruption(); err != nil {
		t.Fatal(err)
	}
	cluster := os.Getenv("HA_K3D_CLUSTER")
	if cluster == "" || target.context != "k3d-"+cluster || !strings.HasPrefix(target.namespace, "ha-") {
		t.Fatal("explicit disposable k3d cluster, matching context and ha- namespace required")
	}
	if os.Getenv("HA_RELEASE_A") == "" || os.Getenv("HA_CHART_DIR") == "" || os.Getenv("HA_IMAGE_REPO") == "" || os.Getenv("HA_IMAGE_TAG") == "" {
		t.Fatal("cold start requires HA_RELEASE_A, HA_CHART_DIR, HA_IMAGE_REPO and HA_IMAGE_TAG")
	}
	provider := os.Getenv("HA_CERT_PROVIDER")
	if provider == "" {
		provider = "self-managed"
	}
	if provider != "self-managed" && provider != "cert-manager" {
		t.Fatalf("unsupported certificate provider %q", provider)
	}
	client, err := target.client()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	if _, err := client.CoreV1().Namespaces().Get(ctx, target.namespace, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		if err == nil {
			t.Fatal("cold-start namespace must not already exist")
		}
		t.Fatalf("check cold-start namespace absence: %v", err)
	}
	values := fmt.Sprintf(`image:
  repository: %s
  tag: %s
  pullPolicy: IfNotPresent
replicaCount: 3
webhook:
  enabled: true
  failurePolicy: Fail
  certManager:
    enabled: %t
affinity:
  nodeAffinity:
    requiredDuringSchedulingIgnoredDuringExecution:
      nodeSelectorTerms:
        - matchExpressions:
            - key: node-role.kubernetes.io/control-plane
              operator: DoesNotExist
  podAntiAffinity:
    requiredDuringSchedulingIgnoredDuringExecution:
      - labelSelector:
          matchLabels:
            app.kubernetes.io/name: homeassistant-operator
            app.kubernetes.io/instance: %s
            control-plane: controller-manager
        topologyKey: kubernetes.io/hostname
`, os.Getenv("HA_IMAGE_REPO"), os.Getenv("HA_IMAGE_TAG"), provider == "cert-manager", os.Getenv("HA_RELEASE_A"))
	valuesFile := filepath.Join(t.TempDir(), "values.yaml")
	if err := os.WriteFile(valuesFile, []byte(values), 0o600); err != nil {
		t.Fatal(err)
	}
	defer func() {
		uninstallCtx, uninstallCancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer uninstallCancel()
		uninstall := exec.CommandContext(uninstallCtx, "helm", "uninstall", os.Getenv("HA_RELEASE_A"),
			"--namespace", target.namespace, "--kubeconfig", target.kubeconfig, "--kube-context", target.context, "--wait")
		if out, err := uninstall.CombinedOutput(); err != nil && !strings.Contains(string(out), "not found") {
			t.Errorf("cleanup helm uninstall: %v: %s", err, out)
		}
		deleteCtx, deleteCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer deleteCancel()
		deleteNS := exec.CommandContext(deleteCtx, "kubectl", "--kubeconfig", target.kubeconfig,
			"--context", target.context, "delete", "namespace", target.namespace, "--ignore-not-found", "--wait=false")
		if out, err := deleteNS.CombinedOutput(); err != nil {
			t.Errorf("cleanup namespace: %v: %s", err, out)
		}
	}()
	install := exec.CommandContext(ctx, "helm", "install", os.Getenv("HA_RELEASE_A"), os.Getenv("HA_CHART_DIR"),
		"--namespace", target.namespace, "--create-namespace", "--skip-crds",
		"--kubeconfig", target.kubeconfig, "--kube-context", target.context,
		"--values", valuesFile, "--wait", "--timeout", "4m")
	if out, err := install.CombinedOutput(); err != nil {
		t.Fatalf("fresh helm install failed: %v: %s", err, out)
	}
	runHACertificateScenario(t, target, os.Getenv("HA_RELEASE_A"), provider)
}

func runHACertificateScenario(t *testing.T, target haTestTarget, release, provider string) {
	t.Helper()
	client, err := target.client()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 9*time.Minute)
	defer cancel()
	selector := "app.kubernetes.io/instance=" + release + ",control-plane=controller-manager"
	secretName := release + "-homeassistant-operator-webhook-server-cert"
	vwcName := release + "-homeassistant-operator-validating-webhook-configuration"
	serviceName := release + "-homeassistant-operator-webhook-service"
	const lock = "a26346d9.homeassistant.io"

	waitReadyPods := func() ([]corev1.Pod, error) {
		var ready []corev1.Pod
		err := wait.PollUntilContextTimeout(ctx, 2*time.Second, 3*time.Minute, true, func(context.Context) (bool, error) {
			pods, err := haPods(ctx, client, target.namespace, selector)
			if err != nil {
				return false, nil
			}
			nodes := map[string]bool{}
			ready = ready[:0]
			for _, pod := range pods.Items {
				if pod.DeletionTimestamp != nil {
					continue
				}
				isReady := false
				for _, condition := range pod.Status.Conditions {
					if condition.Type == corev1.PodReady && condition.Status == corev1.ConditionTrue {
						isReady = true
					}
				}
				if !isReady {
					continue
				}
				if pod.Spec.NodeName == "" || nodes[pod.Spec.NodeName] {
					return false, nil
				}
				nodes[pod.Spec.NodeName] = true
				ready = append(ready, pod)
			}
			return len(ready) == 3, nil
		})
		return ready, err
	}
	holder := func() (*corev1.Pod, error) {
		lease, err := haLease(ctx, client, target.namespace, lock)
		if err != nil {
			return nil, err
		}
		observed, err := haPods(ctx, client, target.namespace, selector)
		if err != nil {
			return nil, err
		}
		return haLeaseHolder(lease, observed.Items, target.namespace)
	}
	webhookConfig := func() (*admissionregistrationv1.ValidatingWebhookConfiguration, []byte, error) {
		vwc, err := client.AdmissionregistrationV1().ValidatingWebhookConfigurations().Get(ctx, vwcName, metav1.GetOptions{})
		if err != nil {
			return nil, nil, err
		}
		for _, hook := range vwc.Webhooks {
			if hook.Name == "vhomeassistant-v1.kb.io" && hook.ClientConfig.Service != nil && len(hook.ClientConfig.CABundle) > 0 {
				return vwc, hook.ClientConfig.CABundle, nil
			}
		}
		return vwc, nil, fmt.Errorf("webhook CA bundle not injected yet")
	}
	certFingerprint := func(secret *corev1.Secret, key string) (string, error) {
		block, _ := pem.Decode(secret.Data[key])
		if block == nil {
			return "", fmt.Errorf("no PEM in %s", key)
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return "", err
		}
		sum := sha256.Sum256(cert.Raw)
		return hex.EncodeToString(sum[:]), nil
	}
	waitProjected := func() (string, string, error) {
		var leaf, ca string
		err := wait.PollUntilContextTimeout(ctx, 2*time.Second, 3*time.Minute, true, func(context.Context) (bool, error) {
			secret, err := client.CoreV1().Secrets(target.namespace).Get(ctx, secretName, metav1.GetOptions{})
			if err != nil {
				return false, nil
			}
			leaf, err = certFingerprint(secret, "tls.crt")
			if err != nil {
				return false, nil
			}
			ca, err = certFingerprint(secret, "ca.crt")
			if err != nil && provider == "self-managed" {
				return false, nil
			}
			_, caBundle, err := webhookConfig()
			if err != nil {
				return false, nil
			}
			roots := x509.NewCertPool()
			if !roots.AppendCertsFromPEM(caBundle) {
				return false, nil
			}
			ready, err := waitReadyPods()
			if err != nil || len(ready) < 3 {
				return false, nil
			}
			serverName := serviceName + "." + target.namespace + ".svc"
			for _, pod := range ready {
				fp, err := servedWebhookFingerprint(ctx, target, pod, serverName, roots)
				if err != nil || fp != leaf {
					return false, nil
				}
			}
			return true, nil
		})
		return leaf, ca, err
	}

	if _, err := waitReadyPods(); err != nil {
		t.Fatalf("initial three ready replicas not observed: %v", err)
	}
	leafBefore, caBefore, err := waitProjected()
	if err != nil {
		t.Fatalf("initial serving certificate not projected/trusted on every replica: %v", err)
	}
	short := func(value string) string {
		if len(value) < 12 {
			return value
		}
		return value[:12]
	}
	verifyHAAdmission(t, target, release)
	t.Logf("initial certificate verified on three replicas (leaf %s, ca %s)", short(leafBefore), short(caBefore))

	leader, err := holder()
	if err != nil {
		t.Fatal(err)
	}
	var follower *corev1.Pod
	ready, err := waitReadyPods()
	if err != nil {
		t.Fatal(err)
	}
	for i := range ready {
		if ready[i].UID != leader.UID {
			follower = &ready[i]
			break
		}
	}
	if follower == nil {
		t.Fatal("no follower pod found for restart scenario")
	}
	followerUID := follower.UID
	if err := client.CoreV1().Pods(target.namespace).Delete(ctx, follower.Name, metav1.DeleteOptions{}); err != nil {
		t.Fatalf("restart follower pod: %v", err)
	}
	readyAfterRestart, err := waitReadyPods()
	if err != nil {
		t.Fatalf("three replicas did not recover after follower restart: %v", err)
	}
	replaced := false
	for _, pod := range readyAfterRestart {
		if pod.UID == followerUID {
			t.Fatalf("terminating follower pod %s was counted as a ready replacement", follower.Name)
		}
		if pod.UID != leader.UID {
			replaced = true
		}
	}
	if !replaced {
		t.Fatal("restarted follower replacement was not observed among ready replicas")
	}
	if _, _, err := waitProjected(); err != nil {
		t.Fatalf("certificate projection failed after follower restart: %v", err)
	}
	verifyHAAdmission(t, target, release)
	t.Log("follower restart preserved certificate projection and admission")

	leader, err = holder()
	if err != nil {
		t.Fatal(err)
	}
	if provider == "self-managed" {
		// Replacing the public CA bytes forces cert-controller to issue a new
		// CA and leaf without exposing or logging any private key material.
		patch := map[string]any{"data": map[string]string{"ca.crt": base64.StdEncoding.EncodeToString([]byte("invalid-rotation-test"))}}
		raw, err := json.Marshal(patch)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := client.CoreV1().Secrets(target.namespace).Patch(ctx, secretName, types.MergePatchType, raw, metav1.PatchOptions{}); err != nil {
			t.Fatalf("trigger self-managed certificate rotation: %v", err)
		}
	} else {
		if err := client.CoreV1().Secrets(target.namespace).Delete(ctx, secretName, metav1.DeleteOptions{}); err != nil {
			t.Fatalf("trigger cert-manager certificate reissue: %v", err)
		}
	}
	if err := client.CoreV1().Pods(target.namespace).Delete(ctx, leader.Name, metav1.DeleteOptions{}); err != nil {
		t.Fatalf("delete leader during rotation: %v", err)
	}
	leafAfter, caAfter, err := waitProjected()
	if err != nil {
		t.Fatalf("rotation did not stabilize on all replicas: %v", err)
	}
	if _, err := waitReadyPods(); err != nil {
		t.Fatalf("three ready replicas did not recover after rotation and leader loss: %v", err)
	}
	if _, err := holder(); err != nil {
		t.Fatalf("leader not observed after rotation: %v", err)
	}
	verifyHAAdmission(t, target, release)
	if leafAfter == leafBefore {
		t.Fatal("controlled rotation did not replace the serving leaf certificate")
	}
	if provider == "self-managed" && caAfter == caBefore {
		t.Fatal("CA rotation did not replace the CA certificate")
	}
	t.Logf("rotation and leader loss stabilized (new leaf %s, ca %s)", short(leafAfter), short(caAfter))
}

func servedWebhookFingerprint(ctx context.Context, target haTestTarget, pod corev1.Pod, serverName string, roots *x509.CertPool) (string, error) {
	remotePort, err := haWebhookPort(&pod)
	if err != nil {
		return "", err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	cmd := exec.CommandContext(ctx, "kubectl", "--kubeconfig", target.kubeconfig, "--context", target.context,
		"-n", target.namespace, "port-forward", "pod/"+pod.Name, fmt.Sprintf("%d:%d", port, remotePort))
	if err := cmd.Start(); err != nil {
		return "", err
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	err = wait.PollUntilContextTimeout(ctx, 100*time.Millisecond, 8*time.Second, true, func(context.Context) (bool, error) {
		conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), time.Second)
		if err != nil {
			return false, nil
		}
		_ = conn.Close()
		return true, nil
	})
	if err != nil {
		return "", err
	}
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	conn, err := tls.DialWithDialer(dialer, "tcp", fmt.Sprintf("127.0.0.1:%d", port), &tls.Config{
		RootCAs: roots, ServerName: serverName, MinVersion: tls.VersionTLS12,
	})
	if err != nil {
		return "", err
	}
	defer func() { _ = conn.Close() }()
	certs := conn.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return "", fmt.Errorf("webhook presented no certificate")
	}
	sum := sha256.Sum256(certs[0].Raw)
	return hex.EncodeToString(sum[:]), nil
}
