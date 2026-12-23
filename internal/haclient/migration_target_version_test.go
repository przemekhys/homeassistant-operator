package haclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
)

func TestObserveCoreVersionReadsOnlyInitialHandshake(t *testing.T) {
	for _, tt := range []struct {
		name, message, want string
		ok                  bool
	}{
		{"valid", `{"type":"auth_required","ha_version":"2026.12.2"}`, "2026.12.2", true},
		{"missing version", `{"type":"auth_required"}`, "", false},
		{"wrong type", `{"type":"auth_ok","ha_version":"2026.12.2"}`, "", false},
		{"oversized", `{"type":"auth_required","ha_version":"` + strings.Repeat("x", 5000) + `"}`, "", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			received := make(chan bool, 1)
			upgrader := websocket.Upgrader{}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/websocket" {
					t.Errorf("unexpected path %s", r.URL.Path)
					return
				}
				conn, err := upgrader.Upgrade(w, r, nil)
				if err != nil {
					return
				}
				defer func() { _ = conn.Close() }()
				_ = conn.WriteMessage(websocket.TextMessage, []byte(tt.message))
				kind, _, err := conn.ReadMessage()
				received <- err == nil && (kind == websocket.TextMessage || kind == websocket.BinaryMessage)
			}))
			defer server.Close()
			got, err := NewClient(server.URL).ObserveCoreVersion(context.Background())
			if (err == nil) != tt.ok || got != tt.want {
				t.Fatalf("version=%q err=%v", got, err)
			}
			if <-received {
				t.Fatal("version observation sent an authentication or command message")
			}
		})
	}
}
