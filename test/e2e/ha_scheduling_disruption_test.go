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
	policyv1 "k8s.io/api/policy/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
)

// TestHASchedulingDisruption installs the HA profile on an explicit disposable
// k3d cluster and exercises Pending recovery plus eviction under the PDB.
func TestHASchedulingDisruption(t *testing.T) {
	if os.Getenv("HA_DISRUPTION_TEST") != "true" {
		t.Skip("set HA_DISRUPTION_TEST=true for the isolated scheduling/disruption test")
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
	if cluster == "" || target.context != "k3d-"+cluster || release == "" || !strings.HasPrefix(target.namespace, "ha-") ||
		os.Getenv("HA_CHART_DIR") == "" || os.Getenv("HA_IMAGE_REPO") == "" || os.Getenv("HA_IMAGE_TAG") == "" {
		t.Fatal("explicit disposable k3d cluster, release, chart and image are required")
	}
	client, err := target.client()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 9*time.Minute)
	defer cancel()
	if _, err := client.CoreV1().Namespaces().Get(ctx, target.namespace, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		if err == nil {
			t.Fatal("disruption-test namespace must not already exist")
		}
		t.Fatalf("check disruption-test namespace absence: %v", err)
	}
	values := fmt.Sprintf(`image:
  repository: %s
  tag: %s
  pullPolicy: IfNotPresent
replicaCount: 3
highAvailability:
  enabled: true
webhook:
  enabled: false
affinity:
  nodeAffinity:
    requiredDuringSchedulingIgnoredDuringExecution:
      nodeSelectorTerms:
        - matchExpressions:
            - key: node-role.kubernetes.io/control-plane
              operator: DoesNotExist
`, os.Getenv("HA_IMAGE_REPO"), os.Getenv("HA_IMAGE_TAG"))
	valuesFile := filepath.Join(t.TempDir(), "values.yaml")
	if err := os.WriteFile(valuesFile, []byte(values), 0o600); err != nil {
		t.Fatal(err)
	}
	defer func() {
		uninstallCtx, uninstallCancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer uninstallCancel()
		uninstall := exec.CommandContext(uninstallCtx, "helm", "uninstall", release,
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
	install := exec.CommandContext(ctx, "helm", "install", release, os.Getenv("HA_CHART_DIR"),
		"--namespace", target.namespace, "--create-namespace", "--skip-crds",
		"--kubeconfig", target.kubeconfig, "--kube-context", target.context,
		"--values", valuesFile, "--wait", "--timeout", "4m")
	if out, err := install.CombinedOutput(); err != nil {
		t.Fatalf("HA helm install failed: %v: %s", err, out)
	}

	selector := "app.kubernetes.io/instance=" + release + ",control-plane=controller-manager"
	readyPods := func(want int) ([]corev1.Pod, error) {
		var ready []corev1.Pod
		err := wait.PollUntilContextTimeout(ctx, 2*time.Second, 3*time.Minute, true, func(pollCtx context.Context) (bool, error) {
			pods, err := haPods(pollCtx, client, target.namespace, selector)
			if err != nil {
				return false, nil
			}
			ready = ready[:0]
			nodes := map[string]bool{}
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
			return len(ready) == want, nil
		})
		return ready, err
	}
	initial, err := readyPods(3)
	if err != nil {
		t.Fatalf("three ready replicas on distinct nodes not observed: %v", err)
	}
	pdb, err := client.PolicyV1().PodDisruptionBudgets(target.namespace).Get(ctx, release+"-homeassistant-operator", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("HA PDB missing: %v", err)
	}
	if pdb.Spec.MinAvailable == nil || pdb.Spec.MinAvailable.IntValue() != 2 {
		t.Fatalf("unexpected PDB minAvailable: %#v", pdb.Spec.MinAvailable)
	}
	if pdb.Spec.Selector == nil || pdb.Spec.Selector.MatchLabels["app.kubernetes.io/instance"] != release ||
		pdb.Spec.Selector.MatchLabels["control-plane"] != "controller-manager" {
		t.Fatalf("PDB selector does not match release pods: %#v", pdb.Spec.Selector)
	}
	t.Log("three replicas placed on distinct nodes; PDB minAvailable=2 matches the release selector")

	// Cordon one of the three nodes and delete its pod: the replacement must
	// remain Pending until the node returns, then recover.
	node := initial[0].Spec.NodeName
	if !strings.HasPrefix(node, "k3d-"+cluster+"-agent-") {
		t.Fatal("expected operator pods on k3d agent nodes")
	}
	uncordonNode := func(nodeName string) {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanupCancel()
		patch := []byte(`{"spec":{"unschedulable":false}}`)
		_, _ = client.CoreV1().Nodes().Patch(cleanupCtx, nodeName, types.MergePatchType, patch, metav1.PatchOptions{})
	}
	uncordon := func() { uncordonNode(node) }
	defer uncordon()
	if _, err := client.CoreV1().Nodes().Patch(ctx, node, types.MergePatchType, []byte(`{"spec":{"unschedulable":true}}`), metav1.PatchOptions{}); err != nil {
		t.Fatalf("cordon test node: %v", err)
	}
	if err := client.CoreV1().Pods(target.namespace).Delete(ctx, initial[0].Name, metav1.DeleteOptions{}); err != nil {
		t.Fatalf("delete pod on cordoned node: %v", err)
	}
	err = wait.PollUntilContextTimeout(ctx, 2*time.Second, 2*time.Minute, true, func(pollCtx context.Context) (bool, error) {
		pods, err := haPods(pollCtx, client, target.namespace, selector)
		if err != nil {
			return false, nil
		}
		pending := 0
		for _, pod := range pods.Items {
			if pod.Status.Phase == corev1.PodPending {
				for _, condition := range pod.Status.Conditions {
					if condition.Type == corev1.PodScheduled && condition.Status == corev1.ConditionFalse && condition.Reason == corev1.PodReasonUnschedulable {
						pending++
					}
				}
			}
		}
		return pending == 1, nil
	})
	if err != nil {
		t.Fatalf("third replica did not remain Pending without a third schedulable node: %v", err)
	}
	if _, err := readyPods(2); err != nil {
		t.Fatalf("remaining replicas were not healthy while one was Pending: %v", err)
	}
	uncordon()
	if _, err := readyPods(3); err != nil {
		t.Fatalf("three replicas did not recover after node returned: %v", err)
	}
	t.Log("third replica Pending on cordoned node and recovered after uncordon")

	// Eviction is subject to PDB; keep the replacement Pending by cordoning
	// the evicted pod's node so a second eviction must be rejected by the PDB.
	ready, err := readyPods(3)
	if err != nil {
		t.Fatal(err)
	}
	evictPod := ready[0]
	evictNode := evictPod.Spec.NodeName
	if !strings.HasPrefix(evictNode, "k3d-"+cluster+"-agent-") {
		t.Fatal("expected eviction target on a k3d agent node")
	}
	defer uncordonNode(evictNode)
	if _, err := client.CoreV1().Nodes().Patch(ctx, evictNode, types.MergePatchType, []byte(`{"spec":{"unschedulable":true}}`), metav1.PatchOptions{}); err != nil {
		t.Fatalf("cordon eviction node: %v", err)
	}
	grace := int64(30)
	evict := func(podName string) error {
		return client.CoreV1().Pods(target.namespace).EvictV1(ctx, &policyv1.Eviction{
			ObjectMeta:    metav1.ObjectMeta{Name: podName, Namespace: target.namespace},
			DeleteOptions: &metav1.DeleteOptions{GracePeriodSeconds: &grace},
		})
	}
	if err := evict(evictPod.Name); err != nil {
		t.Fatalf("first eviction should be allowed with three ready replicas: %v", err)
	}
	err = wait.PollUntilContextTimeout(ctx, time.Second, 30*time.Second, true, func(pollCtx context.Context) (bool, error) {
		current, err := client.PolicyV1().PodDisruptionBudgets(target.namespace).Get(pollCtx, release+"-homeassistant-operator", metav1.GetOptions{})
		if err != nil {
			return false, nil
		}
		return current.Status.DisruptionsAllowed == 0 && current.Status.CurrentHealthy == 2, nil
	})
	if err != nil {
		t.Fatalf("PDB did not record the allowed disruption: %v", err)
	}
	pendingReplacement := false
	err = wait.PollUntilContextTimeout(ctx, time.Second, 30*time.Second, true, func(pollCtx context.Context) (bool, error) {
		pods, err := haPods(pollCtx, client, target.namespace, selector)
		if err != nil {
			return false, nil
		}
		for _, pod := range pods.Items {
			if pod.UID != evictPod.UID && pod.Status.Phase == corev1.PodPending {
				pendingReplacement = true
			}
		}
		return pendingReplacement, nil
	})
	if err != nil {
		t.Fatalf("replacement did not remain Pending on the cordoned node: %v", err)
	}
	remaining := ready[1:]
	if err := evict(remaining[0].Name); err == nil {
		t.Fatal("second eviction was allowed despite PDB minAvailable=2")
	} else if !apierrors.IsTooManyRequests(err) || !strings.Contains(err.Error(), "disruption budget") {
		t.Fatalf("expected PDB TooManyRequests rejection, got: %v", err)
	}
	t.Log("second eviction rejected with PDB TooManyRequests while replacement stayed Pending")
	uncordonNode(evictNode)
	if _, err := readyPods(3); err != nil {
		t.Fatalf("three replicas did not recover after uncordon following eviction: %v", err)
	}
	err = wait.PollUntilContextTimeout(ctx, time.Second, 3*time.Minute, true, func(pollCtx context.Context) (bool, error) {
		current, err := client.PolicyV1().PodDisruptionBudgets(target.namespace).Get(pollCtx, release+"-homeassistant-operator", metav1.GetOptions{})
		if err != nil {
			return false, nil
		}
		return current.Status.DisruptionsAllowed >= 1 && current.Status.CurrentHealthy == 3, nil
	})
	if err != nil {
		t.Fatalf("PDB did not recover after replacement: %v", err)
	}
}
