/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"sigs.k8s.io/controller-runtime/pkg/healthz"
)

func TestWebhookReadiness(t *testing.T) {
	registered := make(chan struct{})
	checks := 0
	server := func(*http.Request) error { checks++; return nil }
	check := webhookReadiness(registered, server)
	done := make(chan error, 1)
	go func() { done <- check(nil) }()
	select {
	case err := <-done:
		if err == nil || checks != 0 {
			t.Fatal("unregistered handlers must make readiness fail without checking TLS")
		}
	case <-time.After(time.Second):
		t.Fatal("readiness blocked while handlers were not registered")
	}
	close(registered)
	if err := webhookReadiness(registered, func(*http.Request) error {
		return errors.New("TLS unavailable")
	})(nil); err == nil {
		t.Fatal("TLS failure must fail readiness")
	}
	// No leader state is involved: a follower with local handlers and TLS is ready.
	if err := check(nil); err != nil || checks != 1 {
		t.Fatalf("registered and reachable follower should be ready: %v", err)
	}
}

func TestWebhookReadinessDisabled(t *testing.T) {
	if err := webhookReadyCheck(false, nil, nil)(nil); err != nil {
		t.Fatalf("disabled webhook must not block readiness: %v", err)
	}
}

func TestWebhookNamedReadyzCheck(t *testing.T) {
	registered := make(chan struct{})
	close(registered)
	handler := &healthz.Handler{Checks: map[string]healthz.Checker{
		webhookReadinessCheckName: webhookReadyCheck(true, registered, func(*http.Request) error { return nil }),
	}}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/"+webhookReadinessCheckName, nil))
	if response.Code != http.StatusOK {
		t.Fatalf("named webhook readiness endpoint status = %d, want 200", response.Code)
	}
}
