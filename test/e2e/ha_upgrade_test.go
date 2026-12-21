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
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

// TestHAUpgrade upgrades both legacy single-replica and HA releases on an
// explicit disposable k3d cluster and checks that a managed CR keeps its UID.
func TestHAUpgrade(t *testing.T) {
	if os.Getenv("HA_UPGRADE_TEST") != "true" {
		t.Skip("set HA_UPGRADE_TEST=true for the isolated Helm upgrade test")
	}
	target := haTestTarget{
		kubeconfig: os.Getenv("HA_KUBECONFIG"), context: os.Getenv("HA_CONTEXT"),
		namespace: os.Getenv("HA_NAMESPACE"), disruptive: os.Getenv("HA_DISRUPTIVE") == "true",
	}
	if err := target.requireDisruption(); err != nil {
		t.Fatal(err)
	}
	cluster := os.Getenv("HA_K3D_CLUSTER")
	if cluster == "" || target.context != "k3d-"+cluster || !strings.HasPrefix(target.namespace, "ha-") ||
		os.Getenv("HA_CHART_DIR") == "" || os.Getenv("HA_IMAGE_REPO") == "" || os.Getenv("HA_IMAGE_TAG") == "" {
		t.Fatal("explicit disposable k3d cluster, chart and image are required")
	}
	client, err := target.client()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	singleNS := target.namespace + "-single"
	haNS := target.namespace + "-ha"
	for _, ns := range []string{singleNS, haNS} {
		if _, err := client.CoreV1().Namespaces().Get(ctx, ns, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
			if err == nil {
				t.Fatalf("upgrade-test namespace %q must not already exist", ns)
			}
			t.Fatalf("check upgrade-test namespace %q absence: %v", ns, err)
		}
	}
	chartDir := os.Getenv("HA_CHART_DIR")
	imageRepo, imageTag := os.Getenv("HA_IMAGE_REPO"), os.Getenv("HA_IMAGE_TAG")

	installValues := func(ha bool) string {
		haSection := ""
		if ha {
			haSection = `highAvailability:
  enabled: true
affinity:
  nodeAffinity:
    requiredDuringSchedulingIgnoredDuringExecution:
      nodeSelectorTerms:
        - matchExpressions:
            - key: node-role.kubernetes.io/control-plane
              operator: DoesNotExist
`
		}
		values := fmt.Sprintf(`image:
  repository: %s
  tag: %s
  pullPolicy: IfNotPresent
replicaCount: %d
webhook:
  enabled: false
%s`, imageRepo, imageTag, map[bool]int{false: 1, true: 3}[ha], haSection)
		file := filepath.Join(t.TempDir(), "values.yaml")
		if err := os.WriteFile(file, []byte(values), 0o600); err != nil {
			t.Fatal(err)
		}
		return file
	}
	runHelm := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, "helm", append(args, "--kubeconfig", target.kubeconfig, "--kube-context", target.context)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("helm %s failed: %v: %s", strings.Join(args, " "), err, out)
		}
	}
	cleanup := func(ns, release string) {
		uninstallCtx, uninstallCancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer uninstallCancel()
		uninstall := exec.CommandContext(uninstallCtx, "helm", "uninstall", release,
			"--namespace", ns, "--kubeconfig", target.kubeconfig, "--kube-context", target.context, "--wait")
		if out, err := uninstall.CombinedOutput(); err != nil && !strings.Contains(string(out), "not found") {
			t.Errorf("cleanup helm uninstall %s: %v: %s", release, err, out)
		}
		deleteCtx, deleteCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer deleteCancel()
		del := exec.CommandContext(deleteCtx, "kubectl", "--kubeconfig", target.kubeconfig,
			"--context", target.context, "delete", "namespace", ns, "--ignore-not-found", "--wait=false")
		if out, err := del.CombinedOutput(); err != nil {
			t.Errorf("cleanup namespace %s: %v: %s", ns, err, out)
		}
	}
	restConfig := kubeConfigFromTargetForUpgrade(t, target)
	dyn, err := dynamic.NewForConfig(restConfig)
	if err != nil {
		t.Fatal(err)
	}
	gvr := schema.GroupVersionResource{Group: "ha.homeassistant.io", Version: "v1", Resource: "homeassistantconfigurations"}

	runScenario := func(ha bool) {
		ns := singleNS
		release := "ha-upg-s1"
		want := 1
		if ha {
			ns = haNS
			release = "ha-upg-h1"
			want = 3
		}
		values := installValues(ha)
		defer cleanup(ns, release)
		runHelm("install", release, chartDir, "--namespace", ns, "--create-namespace", "--skip-crds", "--values", values, "--wait", "--timeout", "4m")
		probe := &unstructured.Unstructured{Object: map[string]interface{}{
			"apiVersion": "ha.homeassistant.io/v1", "kind": "HomeAssistantConfiguration",
			"metadata": map[string]interface{}{"name": "upgrade-probe", "namespace": ns},
			"spec": map[string]interface{}{
				"homeAssistantRef": map[string]interface{}{"name": "upgrade-probe"},
				"configuration":    "default_config:\n",
			},
		}}
		created, err := dyn.Resource(gvr).Namespace(ns).Create(ctx, probe, metav1.CreateOptions{})
		if err != nil {
			t.Fatalf("create probe CR in %s: %v", ns, err)
		}
		beforeUID := created.GetUID()
		runHelm("upgrade", release, chartDir, "--namespace", ns, "--skip-crds", "--values", values,
			"--set-string", fmt.Sprintf("podAnnotations.upgrade-check=%d", time.Now().UnixNano()), "--wait", "--timeout", "5m")
		selector := "app.kubernetes.io/instance=" + release + ",control-plane=controller-manager"
		err = wait.PollUntilContextTimeout(ctx, 2*time.Second, 2*time.Minute, true, func(pollCtx context.Context) (bool, error) {
			pods, err := haPods(pollCtx, client, ns, selector)
			if err != nil || len(pods.Items) != want {
				return false, nil
			}
			nodes := map[string]bool{}
			for _, pod := range pods.Items {
				if pod.DeletionTimestamp != nil || pod.Spec.NodeName == "" || nodes[pod.Spec.NodeName] {
					return false, nil
				}
				nodes[pod.Spec.NodeName] = true
				ready := false
				for _, condition := range pod.Status.Conditions {
					if condition.Type == corev1.PodReady && condition.Status == corev1.ConditionTrue {
						ready = true
					}
				}
				if !ready {
					return false, nil
				}
			}
			return true, nil
		})
		if err != nil {
			t.Fatalf("release %s not ready after upgrade with %d replicas: %v", release, want, err)
		}
		after, err := dyn.Resource(gvr).Namespace(ns).Get(ctx, "upgrade-probe", metav1.GetOptions{})
		if err != nil {
			t.Fatalf("probe CR lost after upgrade in %s: %v", ns, err)
		}
		if after.GetUID() != beforeUID {
			t.Fatalf("probe CR UID changed after upgrade: %s -> %s", beforeUID, after.GetUID())
		}
		if ha {
			if _, err := client.PolicyV1().PodDisruptionBudgets(ns).Get(ctx, release+"-homeassistant-operator", metav1.GetOptions{}); err != nil {
				t.Fatalf("HA PDB missing after upgrade: %v", err)
			}
		}
		t.Logf("release %s upgraded with %d ready replica(s); probe CR preserved UID %s", release, want, beforeUID)
	}
	runScenario(false)
	runScenario(true)
}

func kubeConfigFromTargetForUpgrade(t *testing.T, target haTestTarget) *rest.Config {
	t.Helper()
	config := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(
		&clientcmd.ClientConfigLoadingRules{ExplicitPath: target.kubeconfig},
		&clientcmd.ConfigOverrides{CurrentContext: target.context},
	)
	restConfig, err := config.ClientConfig()
	if err != nil {
		t.Fatalf("load explicit kubeconfig: %v", err)
	}
	return restConfig
}
