package haclient

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
)

func TestMigrationWebSocketReadLimit(t *testing.T) {
	for _, stage := range []string{"greeting", "auth", "command"} {
		t.Run(stage, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
				if err != nil {
					return
				}
				defer func() { _ = conn.Close() }()
				large := strings.Repeat("x", 4<<20)
				if stage == "greeting" {
					_ = conn.WriteJSON(map[string]any{"type": "auth_required", "padding": large})
					return
				}
				_ = conn.WriteJSON(map[string]any{"type": "auth_required"})
				var msg map[string]any
				if conn.ReadJSON(&msg) != nil {
					return
				}
				if stage == "auth" {
					_ = conn.WriteJSON(map[string]any{"type": "auth_ok", "padding": large})
					return
				}
				_ = conn.WriteJSON(map[string]any{"type": "auth_ok"})
				if conn.ReadJSON(&msg) == nil {
					_ = conn.WriteJSON(map[string]any{"id": 1, "type": "result", "success": true, "result": large})
				}
			}))
			defer server.Close()
			c := NewMigrationSourceReadClient(server.URL)
			c.requireSecureSource = false // Exercise framing independently of transport policy.
			_, err := c.SendWebSocketCommand(context.Background(), "token", "test", nil)
			if !errors.Is(err, websocket.ErrReadLimit) {
				t.Fatalf("oversized %s was not rejected by read limit: %v", stage, err)
			}
		})
	}
}
