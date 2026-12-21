/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package e2e

import (
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	coordinationv1 "k8s.io/api/coordination/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestHADisruptionRequiresExplicitTarget(t *testing.T) {
	target := haTestTarget{kubeconfig: "/tmp/test-kubeconfig", context: "test", namespace: "test"}
	if target.requireDisruption() == nil {
		t.Fatal("disruption must require opt-in")
	}
	target.disruptive = true
	if err := target.requireDisruption(); err != nil {
		t.Fatal(err)
	}
	target.kubeconfig = "relative"
	if target.requireDisruption() == nil {
		t.Fatal("relative kubeconfig must be rejected")
	}
}

func TestHALeaseHolder(t *testing.T) {
	identity := "operator-a_123"
	lease := &coordinationv1.Lease{ObjectMeta: metav1.ObjectMeta{Namespace: "test"}, Spec: coordinationv1.LeaseSpec{HolderIdentity: &identity}}
	pods := make([]corev1.Pod, 0, 2)
	pods = append(pods, corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "operator-a", Namespace: "test"}})
	pod, err := haLeaseHolder(lease, pods, "test")
	if err != nil || pod.Name != "operator-a" {
		t.Fatalf("holder mapping failed: %v", err)
	}
	if _, err := haLeaseHolder(lease, pods, "other"); err == nil {
		t.Fatal("lease outside namespace must be rejected")
	}
	pods = append(pods, pods[0])
	if _, err := haLeaseHolder(lease, pods, "test"); err == nil {
		t.Fatal("ambiguous pod mapping must be rejected")
	}
}

func TestHAElapsed(t *testing.T) {
	start := time.Unix(100, 0)
	if elapsed, err := haElapsed(start, start.Add(2*time.Minute)); err != nil || elapsed != 2*time.Minute {
		t.Fatalf("unexpected duration %s: %v", elapsed, err)
	}
	if _, err := haElapsed(time.Time{}, start); err == nil {
		t.Fatal("missing timestamp must be unknown")
	}
	if _, err := haElapsed(start, start.Add(-time.Second)); err == nil {
		t.Fatal("reversed timestamps must be rejected")
	}
}

func TestHANodeAndEndpointEvidence(t *testing.T) {
	now := metav1.NewTime(time.Unix(100, 0))
	node := &corev1.Node{Status: corev1.NodeStatus{Conditions: []corev1.NodeCondition{{
		Type: corev1.NodeReady, Status: corev1.ConditionFalse, LastTransitionTime: now,
	}}}}
	if observed, err := haNodeUnavailableAt(node); err != nil || !observed.Equal(now.Time) {
		t.Fatalf("unexpected node observation: %v, %v", observed, err)
	}
	if _, err := haReadyEndpoints(nil); err == nil {
		t.Fatal("missing endpoints must not be interpreted as healthy")
	}
	ready := true
	slices := &discoveryv1.EndpointSliceList{Items: []discoveryv1.EndpointSlice{{Endpoints: []discoveryv1.Endpoint{{
		Conditions: discoveryv1.EndpointConditions{Ready: &ready},
	}}}}}
	if count, err := haReadyEndpoints(slices); err != nil || count != 1 {
		t.Fatalf("unexpected endpoint count: %d, %v", count, err)
	}
	slices.Items[0].Endpoints[0].Conditions.Ready = nil
	if _, err := haReadyEndpoints(slices); err == nil {
		t.Fatal("unknown readiness must not be interpreted as healthy")
	}
}

func TestHAResourceReadiness(t *testing.T) {
	conditions := []metav1.Condition{{Type: "Ready", Status: metav1.ConditionTrue, ObservedGeneration: 2}}
	if err := haResourceReady(2, conditions); err != nil {
		t.Fatal(err)
	}
	if err := haResourceReady(3, conditions); err == nil {
		t.Fatal("stale readiness must not be accepted")
	}
	if err := haResourceReady(2, nil); err == nil {
		t.Fatal("missing readiness must not be accepted")
	}
}

func TestHADeploymentReadiness(t *testing.T) {
	replicas := int32(1)
	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Generation: 2},
		Spec:       appsv1.DeploymentSpec{Replicas: &replicas},
		Status:     appsv1.DeploymentStatus{ObservedGeneration: 2, UpdatedReplicas: 1, AvailableReplicas: 1},
	}
	if err := haDeploymentReady(deployment); err != nil {
		t.Fatal(err)
	}
	deployment.Status.ObservedGeneration = 1
	if err := haDeploymentReady(deployment); err == nil {
		t.Fatal("stale deployment status must not be accepted")
	}
}

func TestHAWebhookPortResolvesNamedPort(t *testing.T) {
	pod := &corev1.Pod{Spec: corev1.PodSpec{Containers: []corev1.Container{{
		Name: "manager", Ports: []corev1.ContainerPort{{Name: "webhook-server", ContainerPort: 9444}},
	}}}}
	if port, err := haWebhookPort(pod); err != nil || port != 9444 {
		t.Fatalf("named webhook port resolution = %d, %v", port, err)
	}
	if _, err := haWebhookPort(&corev1.Pod{}); err == nil {
		t.Fatal("missing named webhook port must fail")
	}
}
