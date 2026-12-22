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
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	coordinationv1 "k8s.io/api/coordination/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
)

// haTestTarget is explicit so that HA tests never fall back to a user's default context.
type haTestTarget struct {
	kubeconfig string
	context    string
	namespace  string
	disruptive bool
}

func (t haTestTarget) client() (kubernetes.Interface, error) {
	if !filepath.IsAbs(t.kubeconfig) || t.context == "" || t.namespace == "" {
		return nil, errors.New("HA tests require an absolute kubeconfig, explicit context and namespace")
	}
	rules := &clientcmd.ClientConfigLoadingRules{ExplicitPath: t.kubeconfig}
	config := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, &clientcmd.ConfigOverrides{
		CurrentContext: t.context,
	})
	restConfig, err := config.ClientConfig()
	if err != nil {
		return nil, fmt.Errorf("load explicit HA test context: %w", err)
	}
	return kubernetes.NewForConfig(restConfig)
}

func (t haTestTarget) requireDisruption() error {
	if !filepath.IsAbs(t.kubeconfig) || t.context == "" || t.namespace == "" || !t.disruptive {
		return errors.New("disruptive HA tests require explicit target and opt-in")
	}
	return nil
}

func haLease(ctx context.Context, client kubernetes.Interface, namespace, name string) (*coordinationv1.Lease, error) {
	if namespace == "" || name == "" {
		return nil, errors.New("lease namespace and name are required")
	}
	return client.CoordinationV1().Leases(namespace).Get(ctx, name, metav1.GetOptions{})
}

func haPods(ctx context.Context, client kubernetes.Interface, namespace, selector string) (*corev1.PodList, error) {
	if namespace == "" || selector == "" {
		return nil, errors.New("pod namespace and selector are required")
	}
	return client.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
}

func haNode(ctx context.Context, client kubernetes.Interface, name string) (*corev1.Node, error) {
	if name == "" {
		return nil, errors.New("node name is required")
	}
	return client.CoreV1().Nodes().Get(ctx, name, metav1.GetOptions{})
}

func haEndpoints(ctx context.Context, client kubernetes.Interface, namespace, selector string) (*discoveryv1.EndpointSliceList, error) {
	if namespace == "" || selector == "" {
		return nil, errors.New("endpoint namespace and selector are required")
	}
	return client.DiscoveryV1().EndpointSlices(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
}

// haLeaseHolder returns an error for missing or ambiguous observations.
func haLeaseHolder(lease *coordinationv1.Lease, pods []corev1.Pod, namespace string) (*corev1.Pod, error) {
	if lease == nil || namespace == "" || lease.Namespace != namespace || lease.Spec.HolderIdentity == nil {
		return nil, errors.New("lease holder is unknown or outside the target namespace")
	}
	holder := *lease.Spec.HolderIdentity
	var matched *corev1.Pod
	for i := range pods {
		pod := &pods[i]
		if pod.Namespace != namespace {
			return nil, errors.New("pod observation outside the target namespace")
		}
		if holder == pod.Name || strings.HasPrefix(holder, pod.Name+"_") {
			if matched != nil {
				return nil, errors.New("ambiguous lease holder")
			}
			matched = pod
		}
	}
	if matched == nil {
		return nil, errors.New("lease holder has no matching pod")
	}
	return matched, nil
}

func haElapsed(start, end time.Time) (time.Duration, error) {
	if start.IsZero() || end.IsZero() || end.Before(start) {
		return 0, errors.New("measurement timestamps are missing or out of order")
	}
	return end.Sub(start), nil
}

// haNodeUnavailableAt reports the observed transition to a non-ready state.
func haNodeUnavailableAt(node *corev1.Node) (time.Time, error) {
	if node == nil {
		return time.Time{}, errors.New("node observation is missing")
	}
	for _, condition := range node.Status.Conditions {
		if condition.Type == corev1.NodeReady && condition.Status != corev1.ConditionTrue {
			if condition.LastTransitionTime.IsZero() {
				return time.Time{}, errors.New("node transition timestamp is missing")
			}
			return condition.LastTransitionTime.Time, nil
		}
	}
	return time.Time{}, errors.New("node is ready or its readiness is unknown")
}

// haReadyEndpoints rejects unknown readiness rather than assuming it is healthy.
func haReadyEndpoints(slices *discoveryv1.EndpointSliceList) (int, error) {
	if slices == nil || len(slices.Items) == 0 {
		return 0, errors.New("endpoint observations are missing")
	}
	count := 0
	for _, slice := range slices.Items {
		for _, endpoint := range slice.Endpoints {
			if endpoint.Conditions.Ready == nil {
				return 0, errors.New("endpoint readiness is unknown")
			}
			if *endpoint.Conditions.Ready {
				count++
			}
		}
	}
	return count, nil
}

// haResourceReady requires an explicit current-generation Ready condition.
// Callers must also verify the actual workload outcome appropriate to the test.
func haResourceReady(generation int64, conditions []metav1.Condition) error {
	if generation <= 0 {
		return errors.New("resource generation is unknown")
	}
	for _, condition := range conditions {
		if condition.Type == "Ready" {
			if condition.ObservedGeneration != generation || condition.Status != metav1.ConditionTrue {
				return errors.New("resource is not ready for the current generation")
			}
			return nil
		}
	}
	return errors.New("resource readiness is unknown")
}

// haDeploymentReady checks the observed workload rather than reconcile success.
func haDeploymentReady(deployment *appsv1.Deployment) error {
	if deployment == nil || deployment.Generation <= 0 || deployment.Spec.Replicas == nil {
		return errors.New("deployment state is unknown")
	}
	if deployment.Status.ObservedGeneration < deployment.Generation ||
		deployment.Status.UpdatedReplicas != *deployment.Spec.Replicas ||
		deployment.Status.AvailableReplicas != *deployment.Spec.Replicas {
		return errors.New("deployment has not reached its desired state")
	}
	return nil
}

// haWebhookPort resolves the named webhook-server container port so tests
// follow custom webhook.port values instead of assuming the default 9443.
func haWebhookPort(pod *corev1.Pod) (int32, error) {
	if pod == nil {
		return 0, errors.New("pod observation is missing")
	}
	for _, container := range pod.Spec.Containers {
		for _, port := range container.Ports {
			if port.Name == "webhook-server" {
				if port.ContainerPort <= 0 {
					return 0, errors.New("webhook-server container port is invalid")
				}
				return port.ContainerPort, nil
			}
		}
	}
	return 0, errors.New("named webhook-server port not found on pod")
}

func haEnsureNamespaceAbsent(ctx context.Context, client kubernetes.Interface, namespace string) error {
	if _, err := client.CoreV1().Namespaces().Get(ctx, namespace, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		if err == nil {
			return fmt.Errorf("test namespace %q must not already exist", namespace)
		}
		return fmt.Errorf("check test namespace %q absence: %w", namespace, err)
	}
	return nil
}

func haWriteValuesFile(t *testing.T, values string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "values.yaml")
	if err := os.WriteFile(file, []byte(values), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

func haHelmCommand(ctx context.Context, target haTestTarget, args ...string) (string, error) {
	command := append([]string{"helm"}, args...)
	command = append(command, "--kubeconfig", target.kubeconfig, "--kube-context", target.context)
	out, err := exec.CommandContext(ctx, command[0], command[1:]...).CombinedOutput()
	return string(out), err
}

func haInstallRelease(ctx context.Context, target haTestTarget, namespace, release, chartDir, valuesFile string) error {
	out, err := haHelmCommand(ctx, target, "install", release, chartDir,
		"--namespace", namespace, "--create-namespace", "--skip-crds",
		"--values", valuesFile, "--wait", "--timeout", "4m")
	if err != nil {
		return fmt.Errorf("helm install failed: %w: %s", err, out)
	}
	return nil
}

// haCleanupHelm gives uninstall and namespace deletion separate deadlines so a
// stalled uninstall cannot prevent namespace cleanup.
func haCleanupHelm(t *testing.T, target haTestTarget, namespace, release string) {
	t.Helper()
	uninstallCtx, uninstallCancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer uninstallCancel()
	uninstall := exec.CommandContext(uninstallCtx, "helm", "uninstall", release,
		"--namespace", namespace, "--kubeconfig", target.kubeconfig, "--kube-context", target.context, "--wait")
	if out, err := uninstall.CombinedOutput(); err != nil && !strings.Contains(string(out), "not found") {
		t.Errorf("cleanup helm uninstall %s: %v: %s", release, err, out)
	}
	deleteCtx, deleteCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer deleteCancel()
	del := exec.CommandContext(deleteCtx, "kubectl", "--kubeconfig", target.kubeconfig,
		"--context", target.context, "delete", "namespace", namespace, "--ignore-not-found", "--wait=false")
	if out, err := del.CombinedOutput(); err != nil {
		t.Errorf("cleanup namespace %s: %v: %s", namespace, err, out)
	}
}
