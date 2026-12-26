package haclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestMigrationSourceReadClientNeverFollowsRedirects(t *testing.T) {
	var calls atomic.Int32
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer destination.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL+"/api/config", http.StatusTemporaryRedirect)
	}))
	defer source.Close()
	c := NewMigrationSourceReadClient(source.URL)
	// Exercise redirect handling independently of the HTTPS policy.
	c.httpClient.Transport = c.httpClient.Transport.(secureSourceTransport).next
	if _, err := c.GetConfig(context.Background(), "private-token"); err == nil {
		t.Fatal("redirect was accepted as source config")
	}
	if calls.Load() != 0 {
		t.Fatal("source credential was sent to a redirect destination")
	}
}

func TestMigrationSourceReadClientRejectsPlaintextBeforeContact(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		calls.Add(1)
	}))
	defer server.Close()
	c := NewMigrationSourceReadClient(server.URL)
	if _, err := c.GetConfig(context.Background(), "private-token"); err == nil {
		t.Fatal("plaintext HTTP accepted")
	}
	if _, err := c.SendWebSocketCommand(context.Background(), "private-token", "test", nil); err == nil {
		t.Fatal("plaintext WebSocket accepted")
	}
	if calls.Load() != 0 {
		t.Fatal("plaintext endpoint was contacted")
	}
}
