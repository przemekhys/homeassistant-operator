/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package controller

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	"github.com/przemekhys/homeassistant-operator/internal/haclient"
)

func TestResolveConfigChecksumPort(t *testing.T) {
	tests := []struct {
		raw  string
		want int32
	}{
		{"", defaultConfigChecksumPort},
		{"8099", 8099},
		{" 9000 ", 9000},
		{"1", 1},
		{"65535", 65535},
		{"0", defaultConfigChecksumPort},
		{"65536", defaultConfigChecksumPort},
		{"not-a-port", defaultConfigChecksumPort},
	}
	for _, tc := range tests {
		if got := resolveConfigChecksumPort(tc.raw); got != tc.want {
			t.Errorf("resolveConfigChecksumPort(%q) = %d, want %d", tc.raw, got, tc.want)
		}
	}
}

func TestShouldReloadConfig(t *testing.T) {
	tests := []struct {
		name       string
		statusHash string
		newHash    string
		synced     bool
		want       bool
	}{
		{"unchanged", "a", "a", false, false},
		{"changed", "a", "b", false, true},
		{"restored content with same status hash", "a", "a", true, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldReloadConfig(tc.statusHash, tc.newHash, tc.synced); got != tc.want {
				t.Fatalf("shouldReloadConfig() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRestartAnnotationValue(t *testing.T) {
	now := time.Unix(0, 12345)
	got := restartAnnotationValue("abc", now)
	if !strings.HasPrefix(got, "abc-restart-") || got == "abc" {
		t.Fatalf("restartAnnotationValue() = %q, want a unique restart token", got)
	}
	if same := restartAnnotationValue("abc", now); same != got {
		t.Fatalf("restartAnnotationValue() is not deterministic for the same time: %q vs %q", same, got)
	}
}

func TestUpdateConfigMapHashAnnotationForcesRestartOnSameHash(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	configMap := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "home-configuration",
			Namespace: "default",
			Annotations: map[string]string{
				configHashAnnotationKey: "abc",
			},
		},
	}
	config := &hav1.HomeAssistantConfiguration{
		ObjectMeta: metav1.ObjectMeta{Name: "config", Namespace: "default"},
		Spec: hav1.HomeAssistantConfigurationSpec{
			HomeAssistantRef: hav1.HomeAssistantReference{Name: "home"},
		},
	}
	reconciler := &HomeAssistantConfigurationReconciler{
		Client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(configMap).Build(),
		Scheme: scheme,
	}

	if err := reconciler.updateConfigMapHashAnnotation(context.Background(), config, "abc"); err != nil {
		t.Fatalf("updateConfigMapHashAnnotation() error = %v", err)
	}

	updated := &corev1.ConfigMap{}
	if err := reconciler.Get(context.Background(), types.NamespacedName{
		Name: "home-configuration", Namespace: "default",
	}, updated); err != nil {
		t.Fatal(err)
	}
	got := updated.Annotations[configHashAnnotationKey]
	if got == "abc" || !strings.HasPrefix(got, "abc-restart-") {
		t.Fatalf("annotation = %q, want a restart token", got)
	}
}

func TestSyncConfigMapFromCRDSetsReloadPending(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := hav1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	config := &hav1.HomeAssistantConfiguration{
		ObjectMeta: metav1.ObjectMeta{
			Name: "config", Namespace: "default", UID: "config-uid",
		},
		Spec: hav1.HomeAssistantConfigurationSpec{
			HomeAssistantRef: hav1.HomeAssistantReference{Name: "home"},
		},
	}
	configMap := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "home-configuration",
			Namespace: "default",
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: "ha.homeassistant.io/v1",
				Kind:       "HomeAssistantConfiguration",
				Name:       config.Name,
				UID:        config.UID,
			}},
		},
		Data: map[string]string{configurationYamlKey: "externally-edited"},
	}
	reconciler := &HomeAssistantConfigurationReconciler{
		Client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(configMap).Build(),
		Scheme: scheme,
	}

	restored, err := reconciler.syncConfigMapFromCRD(
		context.Background(), config, "restored-content")
	if err != nil {
		t.Fatalf("syncConfigMapFromCRD() error = %v", err)
	}
	if !restored {
		t.Fatal("syncConfigMapFromCRD() did not report restored content")
	}

	updated := &corev1.ConfigMap{}
	if err := reconciler.Get(context.Background(), types.NamespacedName{
		Name: "home-configuration", Namespace: "default",
	}, updated); err != nil {
		t.Fatal(err)
	}
	if updated.Data[configurationYamlKey] != "restored-content" {
		t.Fatalf("content = %q, want restored content", updated.Data[configurationYamlKey])
	}
	if updated.Annotations[configReloadPendingAnnotationKey] != "true" {
		t.Fatal("reload-pending annotation was not set")
	}

	if err := reconciler.clearReloadPending(context.Background(), config); err != nil {
		t.Fatalf("clearReloadPending() error = %v", err)
	}
	cleared := &corev1.ConfigMap{}
	if err := reconciler.Get(context.Background(), types.NamespacedName{
		Name: "home-configuration", Namespace: "default",
	}, cleared); err != nil {
		t.Fatal(err)
	}
	if _, ok := cleared.Annotations[configReloadPendingAnnotationKey]; ok {
		t.Fatal("reload-pending annotation was not cleared")
	}
}

func TestIsPermanentConfigCheckError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"invalid configuration", &haclient.Error{InvalidConfiguration: true}, true},
		{"client rejection", &haclient.Error{StatusCode: 400}, true},
		{"auth rejection", &haclient.Error{StatusCode: 401}, true},
		{"server error", &haclient.Error{StatusCode: 500}, false},
		{"transport error", &haclient.Error{Type: haclient.ErrorTypeHTTP}, false},
		{"plain error", errors.New("connection reset"), false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isPermanentConfigCheckError(tc.err); got != tc.want {
				t.Fatalf("isPermanentConfigCheckError() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestBuildStatefulSetRejectsGeneratedConfigurationMountConflict(t *testing.T) {
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{
		corev1.AddToScheme,
		appsv1.AddToScheme,
		hav1.AddToScheme,
	} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	ha := &hav1.HomeAssistant{
		ObjectMeta: metav1.ObjectMeta{Name: "home", Namespace: "default"},
		Spec: hav1.HomeAssistantSpec{
			AdditionalVolumes: &hav1.AdditionalVolumesSpec{
				VolumeMounts: []corev1.VolumeMount{{
					Name:      "extra",
					MountPath: generatedConfigurationMountPath + "/configuration.yaml",
				}},
			},
		},
	}
	reconciler := &HomeAssistantReconciler{
		Client: fake.NewClientBuilder().WithScheme(scheme).Build(),
		Scheme: scheme,
	}

	_, err := reconciler.buildStatefulSet(context.Background(), ha)
	if err == nil {
		t.Fatal("expected a conflict error for a mount below the generated configuration directory")
	}
	if !strings.Contains(err.Error(), "spec.additionalVolumes.volumeMounts[0].mountPath") {
		t.Fatalf("error %q does not identify the conflicting CR field", err)
	}
}
