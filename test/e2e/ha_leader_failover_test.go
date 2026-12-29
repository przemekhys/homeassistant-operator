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
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/clientcmd"
)

// TestHALeaderFailover operates only on a manually provisioned disposable k3d
// cluster. It stops one agent container, then always attempts to restart it.
func TestHALeaderFailover(t *testing.T) {
	if os.Getenv("HA_FAILOVER_TEST") != "true" {
		t.Skip("set HA_FAILOVER_TEST=true for the disposable k3d test")
	}
	cluster := os.Getenv("HA_K3D_CLUSTER")
	release := os.Getenv("HA_RELEASE_A")
	target := haTestTarget{
		kubeconfig: os.Getenv("HA_KUBECONFIG"), context: os.Getenv("HA_CONTEXT"),
		namespace: os.Getenv("HA_NAMESPACE"), disruptive: os.Getenv("HA_DISRUPTIVE") == "true",
	}
	if err := target.requireDisruption(); err != nil {
		t.Fatal(err)
	}
	if cluster == "" || target.context != "k3d-"+cluster || release == "" ||
		!strings.HasPrefix(target.namespace, "ha-") {
		t.Fatal("explicit disposable k3d cluster, matching context, release and ha- namespace required")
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
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	selector := "app.kubernetes.io/instance=" + release + ",control-plane=controller-manager"
	const lock = "a26346d9.homeassistant.io"
	pods, err := haPods(ctx, client, target.namespace, selector)
	if err != nil || len(pods.Items) != 3 {
		t.Fatalf("expected exactly three operator pods: %v", err)
	}
	nodes := map[string]bool{}
	for _, pod := range pods.Items {
		if !strings.HasPrefix(pod.Spec.NodeName, "k3d-"+cluster+"-agent-") || nodes[pod.Spec.NodeName] {
			t.Fatal("operator pods must be on distinct agents of the explicit test cluster")
		}
		nodes[pod.Spec.NodeName] = true
	}
	holder := func(pollCtx context.Context) (*corev1.Pod, error) {
		lease, err := haLease(pollCtx, client, target.namespace, lock)
		if err != nil {
			return nil, err
		}
		observed, err := haPods(pollCtx, client, target.namespace, selector)
		if err != nil {
			return nil, err
		}
		return haLeaseHolder(lease, observed.Items, target.namespace)
	}
	initial, err := holder(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("HA_ADMISSION_TEST") == "true" {
		verifyHAAdmission(t, target, release)
	}
	// A pod restart is a separate scenario from loss of the agent.
	if err := client.CoreV1().Pods(target.namespace).Delete(ctx, initial.Name, metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	var next *corev1.Pod
	err = wait.PollUntilContextTimeout(ctx, time.Second, 2*time.Minute, true, func(pollCtx context.Context) (bool, error) {
		pod, err := holder(pollCtx)
		if err == nil && pod.UID != initial.UID {
			next = pod
			return true, nil
		}
		return false, nil
	})
	if err != nil {
		t.Fatalf("leader was not replaced after pod restart: %v", err)
	}

	gvr := schema.GroupVersionResource{Group: "ha.homeassistant.io", Version: "v1", Resource: "homeassistants"}
	resource := dyn.Resource(gvr).Namespace(target.namespace)
	name := "ha-failover-probe"
	configs := dyn.Resource(schema.GroupVersionResource{
		Group: "ha.homeassistant.io", Version: "v1", Resource: "homeassistantconfigurations",
	}).Namespace(target.namespace)
	configName := name + "-config"
	configProbe := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "ha.homeassistant.io/v1", "kind": "HomeAssistantConfiguration",
		"metadata": map[string]interface{}{"name": configName, "namespace": target.namespace},
		"spec": map[string]interface{}{
			"homeAssistantRef": map[string]interface{}{"name": name},
			"configuration":    "default_config:\n",
		},
	}}
	if _, err := configs.Create(ctx, configProbe, metav1.CreateOptions{}); err != nil {
		t.Fatalf("create test configuration: %v", err)
	}
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = configs.Delete(cleanupCtx, configName, metav1.DeleteOptions{})
	}()
	probe := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "ha.homeassistant.io/v1", "kind": "HomeAssistant",
		"metadata": map[string]interface{}{"name": name, "namespace": target.namespace},
		"spec": map[string]interface{}{
			"version": "stable",
			"service": map[string]interface{}{"port": int64(8123)},
			// Keep the probe workload unschedulable; this scenario only needs
			// the operator-managed Service, not a running Home Assistant pod.
			"resources": map[string]interface{}{"requests": map[string]interface{}{"memory": "100Gi"}},
		},
	}}
	if _, err := resource.Create(ctx, probe, metav1.CreateOptions{}); err != nil {
		t.Fatalf("create uniquely named test resource: %v", err)
	}
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = resource.Delete(cleanupCtx, name, metav1.DeleteOptions{})
	}()
	checkPort := func(pollCtx context.Context, port int32) error {
		return wait.PollUntilContextTimeout(pollCtx, 2*time.Second, 5*time.Minute, true, func(innerCtx context.Context) (bool, error) {
			svc, err := client.CoreV1().Services(target.namespace).Get(innerCtx, name, metav1.GetOptions{})
			if err != nil {
				return false, nil
			}
			for _, p := range svc.Spec.Ports {
				if p.Name == "http" && p.Port == port {
					return true, nil
				}
			}
			return false, nil
		})
	}
	if err := checkPort(ctx, 8123); err != nil {
		t.Fatalf("initial reconciliation did not create Service: %v", err)
	}
	node := next.Spec.NodeName
	if !strings.HasPrefix(node, "k3d-"+cluster+"-agent-") {
		t.Fatal("refusing to stop a non-agent node")
	}
	stopped := true
	defer func() {
		if stopped {
			cleanupCtx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			out, err := exec.CommandContext(cleanupCtx, "docker", "start", node).CombinedOutput()
			if err != nil {
				t.Errorf("restore test agent: %v: %s", err, out)
			}
		}
	}()
	if out, err := exec.CommandContext(ctx, "docker", "stop", node).CombinedOutput(); err != nil {
		t.Fatalf("stop test agent: %v: %s", err, out)
	}
	start := time.Time{}
	err = wait.PollUntilContextTimeout(ctx, 2*time.Second, 3*time.Minute, true, func(pollCtx context.Context) (bool, error) {
		current, err := haNode(pollCtx, client, node)
		if err != nil {
			return false, nil
		}
		if _, err := haNodeUnavailableAt(current); err == nil {
			start = time.Now()
			return true, nil
		}
		return false, nil
	})
	if err != nil {
		t.Fatalf("node loss was not detected: %v", err)
	}
	var recovered *corev1.Pod
	err = wait.PollUntilContextTimeout(ctx, time.Second, 2*time.Minute, true, func(pollCtx context.Context) (bool, error) {
		pod, err := holder(pollCtx)
		if err == nil && pod.Spec.NodeName != node {
			recovered = pod
			return true, nil
		}
		return false, nil
	})
	if err != nil {
		t.Fatalf("leader not recovered within 2 minutes after detection: %v", err)
	}
	t.Logf("new leader %s observed %.1fs after node detection", recovered.Name, time.Since(start).Seconds())
	reconciledBy := time.Now().Add(5 * time.Minute)
	if os.Getenv("HA_ADMISSION_TEST") == "true" {
		service := release + "-homeassistant-operator-webhook-service"
		err = wait.PollUntilContextTimeout(ctx, time.Second, time.Minute, true, func(pollCtx context.Context) (bool, error) {
			slices, err := haEndpoints(pollCtx, client, target.namespace, "kubernetes.io/service-name="+service)
			if err != nil {
				return false, nil
			}
			ready := 0
			for _, slice := range slices.Items {
				for _, endpoint := range slice.Endpoints {
					if endpoint.Conditions.Ready != nil && *endpoint.Conditions.Ready {
						if endpoint.NodeName == nil || *endpoint.NodeName == node {
							return false, nil
						}
						ready++
					}
				}
			}
			return ready >= 2, nil
		})
		if err != nil {
			t.Fatalf("surviving admission endpoints did not become ready: %v", err)
		}
		verifyHAAdmission(t, target, release)
	}
	obj, err := resource.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := unstructured.SetNestedField(obj.Object, int64(8126), "spec", "service", "port"); err != nil {
		t.Fatal(err)
	}
	if _, err := resource.Update(ctx, obj, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	reconcileCtx, reconcileCancel := context.WithDeadline(ctx, reconciledBy)
	defer reconcileCancel()
	if err := checkPort(reconcileCtx, 8126); err != nil {
		t.Fatalf("new leader did not reconcile Service port: %v", err)
	}
	t.Logf("Service port reconciled %.1fs after leader observation", time.Since(reconciledBy.Add(-5*time.Minute)).Seconds())
	restoreCtx, restoreCancel := context.WithTimeout(context.Background(), time.Minute)
	if out, err := exec.CommandContext(restoreCtx, "docker", "start", node).CombinedOutput(); err != nil {
		restoreCancel()
		t.Fatalf("restore agent: %v: %s", err, out)
	}
	restoreCancel()
	stopped = false
	err = wait.PollUntilContextTimeout(ctx, 2*time.Second, 3*time.Minute, true, func(pollCtx context.Context) (bool, error) {
		n, err := haNode(pollCtx, client, node)
		if err != nil {
			return false, nil
		}
		for _, condition := range n.Status.Conditions {
			if condition.Type == corev1.NodeReady && condition.Status == corev1.ConditionTrue {
				return true, nil
			}
		}
		return false, nil
	})
	if err != nil {
		t.Fatal(fmt.Errorf("agent did not recover: %w", err))
	}
	err = wait.PollUntilContextTimeout(ctx, 2*time.Second, 3*time.Minute, true, func(pollCtx context.Context) (bool, error) {
		current, err := haPods(pollCtx, client, target.namespace, selector)
		if err != nil || len(current.Items) != 3 {
			return false, nil
		}
		distinct := map[string]bool{}
		for _, pod := range current.Items {
			if pod.Spec.NodeName == "" || distinct[pod.Spec.NodeName] {
				return false, nil
			}
			distinct[pod.Spec.NodeName] = true
			ready := false
			for _, condition := range pod.Status.Conditions {
				ready = ready || (condition.Type == corev1.PodReady && condition.Status == corev1.ConditionTrue)
			}
			if !ready {
				return false, nil
			}
		}
		_, err = holder(pollCtx)
		return err == nil, nil
	})
	if err != nil {
		t.Fatalf("three ready replicas and one observed Lease holder did not recover: %v", err)
	}
}
