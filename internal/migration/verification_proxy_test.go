package migration

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
)

type verificationProxySource struct{}

type verificationLargeSource struct{}

func (verificationLargeSource) ReadMigrationVerification(_ context.Context, _ string, _, id string) ([]byte, error) {
	return json.Marshal(migrationprotocol.TodoItems{EntityID: id, Items: []migrationprotocol.TodoItem{}})
}

func (verificationProxySource) ReadMigrationVerification(_ context.Context, _ string, _, _ string) ([]byte, error) {
	return []byte(`{"entityId":"todo","items":[{"uid":"a","summary":"A","status":"needs_action"}]}`), nil
}

func TestVerificationProxyRejectsMismatchedRequests(t *testing.T) {
	handler := NewVerificationProxy(verificationProxySource{}, "secret-token", "op", "target", "upload", "restore", "sha256:"+strings.Repeat("a", 64))
	for _, body := range []string{
		`{"operationUID":"wrong","targetUID":"target","uploadID":"upload","restoreID":"restore","items":[{"kind":"TodoItems","id":"todo"}]}`,
		`{"operationUID":"op","targetUID":"target","uploadID":"upload","restoreID":"restore","items":[]}`,
	} {
		request := httptest.NewRequest(http.MethodPost, "/migration/verify", strings.NewReader(body))
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusBadRequest {
			t.Fatalf("mismatched request status = %d", response.Code)
		}
	}
	request := httptest.NewRequest(http.MethodGet, "/migration/verify", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNotFound {
		t.Fatalf("route status = %d", response.Code)
	}
}

func TestVerificationProxyDoesNotReturnToken(t *testing.T) {
	items := []hav1alpha1.MigrationVerificationItem{{Kind: "TodoItems", ID: "todo", ExpectedDigest: "sha256:" + strings.Repeat("a", 64)}}
	setDigest, err := migrationprotocol.VerificationDigest(items)
	if err != nil {
		t.Fatal(err)
	}
	handler := NewVerificationProxy(verificationProxySource{}, "secret-token", "op", "target", "upload", "restore", setDigest)
	body, err := json.Marshal(VerificationProxyRequest{OperationUID: "op", TargetUID: "target", UploadID: "upload", RestoreID: "restore", SetDigest: setDigest, Items: items})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/migration/verify", strings.NewReader(string(body)))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || strings.Contains(response.Body.String(), "secret-token") {
		t.Fatalf("unsafe response: %d %q", response.Code, response.Body.String())
	}
}

func TestVerificationProxyRejectsTooManyItemsAndUnknownRoutes(t *testing.T) {
	items := make([]hav1alpha1.MigrationVerificationItem, 257)
	for index := range items {
		items[index] = hav1alpha1.MigrationVerificationItem{Kind: "TodoItems", ID: string(rune(index + 1)), ExpectedDigest: "sha256:" + strings.Repeat("a", 64)}
	}
	handler := NewVerificationProxy(verificationProxySource{}, "secret-token", "op", "target", "upload", "restore", "sha256:"+strings.Repeat("a", 64))
	body, err := json.Marshal(VerificationProxyRequest{
		OperationUID: "op", TargetUID: "target", UploadID: "upload", RestoreID: "restore",
		SetDigest: "sha256:" + strings.Repeat("a", 64), Items: items,
	})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/migration/verify", strings.NewReader(string(body)))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("too many items status = %d", response.Code)
	}
	request = httptest.NewRequest(http.MethodPost, "/anything-else", nil)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNotFound {
		t.Fatalf("unknown route status = %d", response.Code)
	}
}

func TestVerificationProxyRejectsMissingTokenAndOversizedRequest(t *testing.T) {
	handler := NewVerificationProxy(verificationProxySource{}, "", "op", "target", "upload", "restore", "sha256:"+strings.Repeat("a", 64))
	request := httptest.NewRequest(http.MethodPost, "/migration/verify", strings.NewReader(`{}`))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("missing token status = %d", response.Code)
	}
	handler = NewVerificationProxy(verificationProxySource{}, "secret-token", "op", "target", "upload", "restore", "sha256:"+strings.Repeat("a", 64))
	request = httptest.NewRequest(http.MethodPost, "/migration/verify", strings.NewReader(`{"padding":"`+strings.Repeat("x", maxVerificationMessageBytes)+`"}`))
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("oversized request status = %d", response.Code)
	}
}

func TestVerificationMaximumSetFitsRequestAndResponse(t *testing.T) {
	items := make([]hav1alpha1.MigrationVerificationItem, maxVerificationItems)
	for i := range items {
		items[i] = hav1alpha1.MigrationVerificationItem{
			Kind: "TodoItems", ID: fmt.Sprintf("%03d", i) + strings.Repeat("<", 253),
			ExpectedDigest: "sha256:" + strings.Repeat("a", 64),
		}
	}
	digest, err := migrationprotocol.VerificationDigest(items)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(NewVerificationProxy(verificationLargeSource{}, "token", "op", "target", "upload", "restore", digest))
	defer server.Close()
	client, err := NewVerificationClient(server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.Verify(context.Background(), "op", "target", "upload", "restore", digest, items)
	if err != nil || len(response.Results) != len(items) {
		t.Fatalf("maximum set failed: %v (%d results)", err, len(response.Results))
	}
}
