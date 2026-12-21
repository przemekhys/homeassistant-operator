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
	"io"
	"os"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// TestHALeaderIsolation requires two intentionally provisioned releases with
// webhooks disabled in an isolated test namespace. It never mutates the cluster.
func TestHALeaderIsolation(t *testing.T) {
	if os.Getenv("HA_ISOLATION_TEST") != "true" {
		t.Skip("set HA_ISOLATION_TEST=true for the isolated multi-release test")
	}
	target := haTestTarget{
		kubeconfig: os.Getenv("HA_KUBECONFIG"),
		context:    os.Getenv("HA_CONTEXT"),
		namespace:  os.Getenv("HA_NAMESPACE"),
	}
	releases := []string{os.Getenv("HA_RELEASE_A"), os.Getenv("HA_RELEASE_B")}
	if releases[0] == "" || releases[1] == "" || releases[0] == releases[1] {
		t.Fatal("two distinct release names are required")
	}
	client, err := target.client()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	lock := "a26346d9.homeassistant.io"
	lease, err := haLease(ctx, client, target.namespace, lock)
	if err != nil {
		t.Fatal(err)
	}
	if lease.Namespace != target.namespace || lease.Spec.HolderIdentity == nil {
		t.Fatal("leader Lease has no holder in the configured namespace")
	}
	allPods := []corev1.Pod{}
	for _, release := range releases {
		pods, err := haPods(ctx, client, target.namespace, "app.kubernetes.io/instance="+release+",control-plane=controller-manager")
		if err != nil || len(pods.Items) == 0 {
			t.Fatalf("release %q has no observable pods: %v", release, err)
		}
		allPods = append(allPods, pods.Items...)
		foundLock := false
		for _, pod := range pods.Items {
			stream, err := client.CoreV1().Pods(target.namespace).GetLogs(pod.Name, &corev1.PodLogOptions{Container: "manager"}).Stream(ctx)
			if err != nil {
				t.Fatal(err)
			}
			data, readErr := io.ReadAll(io.LimitReader(stream, 1<<20))
			closeErr := stream.Close()
			if readErr != nil || closeErr != nil {
				t.Fatalf("read manager log: %v / %v", readErr, closeErr)
			}
			if strings.Contains(string(data), fmt.Sprintf("%s/%s", target.namespace, lock)) {
				foundLock = true
			}
		}
		if !foundLock {
			t.Fatalf("release %q did not demonstrate use of the shared lock", release)
		}
	}
	if _, err := haLeaseHolder(lease, allPods, target.namespace); err != nil {
		t.Fatal(err)
	}
	leases, err := client.CoordinationV1().Leases(target.namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, item := range leases.Items {
		if item.Name == lock {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("expected one shared operator Lease, got %d", count)
	}
	t.Log("both installations contend for the same Lease; independent operation in one namespace is unsupported")
}
