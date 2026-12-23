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
	if _, err := NewMigrationSourceReadClient(source.URL).GetConfig(context.Background(), "private-token"); err == nil {
		t.Fatal("redirect was accepted as source config")
	}
	if calls.Load() != 0 {
		t.Fatal("source credential was sent to a redirect destination")
	}
}
