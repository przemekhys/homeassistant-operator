/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package main

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func TestEnsureWebhookSecretConcurrent(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).Build()
	const callers = 8
	start := make(chan struct{})
	errs := make(chan error, callers)
	var wg sync.WaitGroup
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs <- ensureWebhookSecretWithClient(context.Background(), kube, "ha-test", "webhook-cert")
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent bootstrap must tolerate AlreadyExists: %v", err)
		}
	}
	secret := &corev1.Secret{}
	if err := kube.Get(context.Background(), types.NamespacedName{Namespace: "ha-test", Name: "webhook-cert"}, secret); err != nil {
		t.Fatalf("shared bootstrap Secret not found: %v", err)
	}
	if secret.Type != corev1.SecretTypeOpaque {
		t.Fatalf("unexpected Secret type %q", secret.Type)
	}
}

func TestEnsureWebhookSecretPreservesExistingData(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	existing := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "webhook-cert", Namespace: "ha-test"},
		Type:       corev1.SecretTypeOpaque,
		Data:       map[string][]byte{"tls.crt": []byte("existing-public-certificate")},
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(existing).Build()
	if err := ensureWebhookSecretWithClient(context.Background(), kube, "ha-test", "webhook-cert"); err != nil {
		t.Fatal(err)
	}
	current := &corev1.Secret{}
	if err := kube.Get(context.Background(), types.NamespacedName{Namespace: "ha-test", Name: "webhook-cert"}, current); err != nil {
		t.Fatal(err)
	}
	if string(current.Data["tls.crt"]) != "existing-public-certificate" {
		t.Fatal("bootstrap overwrote an existing certificate Secret")
	}
}

func TestWebhookSecretUpdateConflictRequiresFreshRead(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	object := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "webhook-cert", Namespace: "ha-test"},
		Data: map[string][]byte{"state": []byte("old")}}
	updateCalls := 0
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(object).WithInterceptorFuncs(interceptor.Funcs{
		Update: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
			updateCalls++
			if updateCalls == 1 {
				return apierrors.NewConflict(schema.GroupResource{Resource: "secrets"}, "webhook-cert", errors.New("the object has been modified"))
			}
			return c.Update(ctx, obj, opts...)
		},
	}).Build()
	key := types.NamespacedName{Namespace: "ha-test", Name: "webhook-cert"}
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		current := &corev1.Secret{}
		if err := kube.Get(context.Background(), key, current); err != nil {
			return err
		}
		current.Data["state"] = []byte("new")
		return kube.Update(context.Background(), current)
	})
	if err != nil {
		t.Fatalf("conflict retry with fresh read failed: %v", err)
	}
	stored := &corev1.Secret{}
	if err := kube.Get(context.Background(), key, stored); err != nil {
		t.Fatal(err)
	}
	if updateCalls < 2 || string(stored.Data["state"]) != "new" {
		t.Fatalf("expected retry after conflict, calls=%d state=%q", updateCalls, stored.Data["state"])
	}
}

func TestConflictObservingClientCountsConflicts(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithInterceptorFuncs(interceptor.Funcs{
		Update: func(context.Context, client.WithWatch, client.Object, ...client.UpdateOption) error {
			return apierrors.NewConflict(schema.GroupResource{Resource: "secrets"}, "webhook-cert", errors.New("modified"))
		},
	}).Build()
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "webhook-cert", Namespace: "ha-test"}}
	before := testutil.ToFloat64(webhookCertificateConflicts)
	err := conflictObservingClient{Client: kube}.Update(context.Background(), secret)
	if !apierrors.IsConflict(err) {
		t.Fatalf("expected conflict error, got %v", err)
	}
	if after := testutil.ToFloat64(webhookCertificateConflicts); after != before+1 {
		t.Fatalf("conflict counter = %v, want %v", after, before+1)
	}
}

func TestWebhookCertificateServedFromSecret(t *testing.T) {
	ctx := context.Background()
	key := types.NamespacedName{Namespace: "ha-test", Name: "webhook-cert"}
	kube := newWebhookTestClient(t)
	if _, err := webhookCertificateFromSecret(ctx, kube, key); err == nil {
		t.Fatal("missing certificate Secret must fail the handshake")
	}
	if err := ensureWebhookSecretWithClient(ctx, kube, key.Namespace, key.Name); err != nil {
		t.Fatal(err)
	}
	if _, err := webhookCertificateFromSecret(ctx, kube, key); err == nil {
		t.Fatal("empty bootstrap Secret must fail the handshake")
	}
	for _, serial := range []int64{11, 22} {
		certPEM, keyPEM := testCertificatePEM(t, serial)
		storeWebhookCertificate(t, kube, key, certPEM, keyPEM)
		certificate, err := webhookCertificateFromSecret(ctx, kube, key)
		if err != nil {
			t.Fatal(err)
		}
		if certificate.Leaf == nil || certificate.Leaf.SerialNumber.Cmp(big.NewInt(serial)) != 0 {
			t.Fatalf("expected the current Secret certificate with serial %d", serial)
		}
	}
}

func TestCheckWebhookCAInjected(t *testing.T) {
	key := types.NamespacedName{Namespace: "ha-test", Name: "webhook-cert"}
	config := func(name string, bundles ...string) *admissionregistrationv1.ValidatingWebhookConfiguration {
		vwc := &admissionregistrationv1.ValidatingWebhookConfiguration{ObjectMeta: metav1.ObjectMeta{Name: name}}
		for _, bundle := range bundles {
			vwc.Webhooks = append(vwc.Webhooks, admissionregistrationv1.ValidatingWebhook{
				ClientConfig: admissionregistrationv1.WebhookClientConfig{CABundle: []byte(bundle)},
			})
		}
		return vwc
	}
	secret := func(ca string) *corev1.Secret {
		return &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: key.Name, Namespace: key.Namespace},
			Data:       map[string][]byte{"ca.crt": []byte(ca)},
		}
	}
	for name, tc := range map[string]struct {
		objects []client.Object
		want    bool
	}{
		"every webhook of every configuration": {[]client.Object{secret("ca"), config("main", "ca", "ca"), config("migration", "ca")}, true},
		"CA not generated yet":                 {[]client.Object{secret(""), config("main", ""), config("migration", "")}, false},
		"one webhook without a bundle":         {[]client.Object{secret("ca"), config("main", "ca", ""), config("migration", "ca")}, false},
		"second configuration not injected":    {[]client.Object{secret("ca"), config("main", "ca"), config("migration", "")}, false},
		"bundle of a previous CA":              {[]client.Object{secret("ca"), config("main", "old"), config("migration", "ca")}, false},
		// cert-controller skips a configuration that is not installed.
		"configuration not installed": {[]client.Object{secret("ca"), config("main", "ca")}, true},
	} {
		t.Run(name, func(t *testing.T) {
			err := checkWebhookCAInjected(context.Background(), newWebhookTestClient(t, tc.objects...), key, []string{"main", "migration"})
			if injected := err == nil; injected != tc.want {
				t.Fatalf("injected = %t, want %t (reason: %v)", injected, tc.want, err)
			}
		})
	}
}

func newWebhookTestClient(t *testing.T, objects ...client.Object) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := admissionregistrationv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).Build()
}

func storeWebhookCertificate(t *testing.T, kube client.Client, key types.NamespacedName, certPEM, keyPEM []byte) {
	t.Helper()
	secret := &corev1.Secret{}
	if err := kube.Get(context.Background(), key, secret); err != nil {
		t.Fatal(err)
	}
	secret.Data = map[string][]byte{"tls.crt": certPEM, "tls.key": keyPEM}
	if err := kube.Update(context.Background(), secret); err != nil {
		t.Fatal(err)
	}
}

func testCertificatePEM(t *testing.T, serial int64) ([]byte, []byte) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(serial),
		Subject:      pkix.Name{CommonName: "ha-test-webhook"},
		NotBefore:    time.Now().Add(-time.Minute),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	if strings.Contains(string(keyPEM), "BEGIN") == false {
		t.Fatal("invalid test key encoding")
	}
	return certPEM, keyPEM
}
