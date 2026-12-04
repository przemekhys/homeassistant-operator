package migration

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
)

func TestVerificationClientUsesOnlyBoundEndpoint(t *testing.T) {
	items := []hav1alpha1.MigrationVerificationItem{{Kind: "TodoItems", ID: "todo", ExpectedDigest: "sha256:" + strings.Repeat("a", 64)}}
	set, err := migrationprotocol.VerificationDigest(items)
	if err != nil {
		t.Fatal(err)
	}
	handler := NewVerificationProxy(verificationProxySource{}, "token", "op", "target", "upload", "restore", set)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client, err := NewVerificationClient(server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := client.Verify(context.Background(), "op", "target", "upload", "restore", set, items)
	if err != nil || got.ResultDigest == "" {
		t.Fatalf("verify = %#v, %v", got, err)
	}
	if _, err := NewVerificationClient("example.invalid", nil); err == nil {
		t.Fatal("non-HTTP endpoint accepted")
	}
}

func TestVerificationClientDoesNotExposeRejectedResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "secret-token", http.StatusBadRequest)
	}))
	t.Cleanup(server.Close)
	client, err := NewVerificationClient(server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.Verify(context.Background(), "op", "target", "upload", "restore",
		"sha256:"+strings.Repeat("a", 64), []hav1alpha1.MigrationVerificationItem{{Kind: "TodoItems", ID: "todo"}})
	if err == nil || strings.Contains(err.Error(), "secret-token") {
		t.Fatalf("unsafe rejection: %v", err)
	}
}

func TestVerificationClientRejectsUnboundResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"schemaVersion":"migration-verification/v1","resultDigest":"","results":[]}`))
	}))
	t.Cleanup(server.Close)
	client, err := NewVerificationClient(server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.Verify(context.Background(), "op", "target", "upload", "restore",
		"sha256:"+strings.Repeat("a", 64), []hav1alpha1.MigrationVerificationItem{{Kind: "TodoItems", ID: "todo"}})
	if err == nil {
		t.Fatal("client accepted response without result digest")
	}
}
