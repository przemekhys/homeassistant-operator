package haclient

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestListEntityRegistry(t *testing.T) {
	client, done := wsHTTPConfigServer(t, func(cmd map[string]interface{}) map[string]interface{} {
		if cmd["type"] != "config/entity_registry/list" {
			t.Fatalf("unexpected command %v", cmd["type"])
		}
		return okResult([]map[string]interface{}{
			{
				"entity_id":       "input_boolean.guest_mode",
				"platform":        "input_boolean",
				"unique_id":       "guest_mode",
				"config_entry_id": nil,
			},
			{
				"entity_id":       "sensor.mqtt_temperature",
				"platform":        "mqtt",
				"unique_id":       "mqtt-temp",
				"config_entry_id": "entry-id",
			},
		})
	})
	defer done()

	entries, err := client.ListEntityRegistry(context.Background(), "token")
	if err != nil {
		t.Fatalf("ListEntityRegistry: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("entries = %#v", entries)
	}
	if entries[0].EntityID != "input_boolean.guest_mode" || entries[0].UniqueID != "guest_mode" {
		t.Fatalf("unexpected first entry: %#v", entries[0])
	}
	if entries[1].ConfigEntryID != "entry-id" {
		t.Fatalf("config entry id lost: %#v", entries[1])
	}
}

func TestListEntityRegistryUnsupported(t *testing.T) {
	client, done := wsHTTPConfigServer(t, func(map[string]interface{}) map[string]interface{} {
		return wsErr("unknown_command")
	})
	defer done()

	_, err := client.ListEntityRegistry(context.Background(), "token")
	if !errors.Is(err, ErrEntityRegistryUnsupported) {
		t.Fatalf("expected ErrEntityRegistryUnsupported, got %v", err)
	}
}

func TestRemoveEntityRegistryEntry(t *testing.T) {
	var removed []string
	client, done := wsHTTPConfigServer(t, func(cmd map[string]interface{}) map[string]interface{} {
		if cmd["type"] != "config/entity_registry/remove" {
			t.Fatalf("unexpected command %v", cmd["type"])
		}
		removed = append(removed, cmd["entity_id"].(string))
		return okResult(nil)
	})
	defer done()

	if err := client.RemoveEntityRegistryEntry(
		context.Background(), "token", "input_boolean.guest_mode",
	); err != nil {
		t.Fatalf("RemoveEntityRegistryEntry: %v", err)
	}
	if len(removed) != 1 || removed[0] != "input_boolean.guest_mode" {
		t.Fatalf("removed = %v", removed)
	}
}

func TestRemoveEntityRegistryEntryNotFoundIsIdempotent(t *testing.T) {
	client, done := wsHTTPConfigServer(t, func(map[string]interface{}) map[string]interface{} {
		return wsErr("not_found")
	})
	defer done()

	if err := client.RemoveEntityRegistryEntry(
		context.Background(), "token", "input_boolean.missing",
	); err != nil {
		t.Fatalf("missing entry must be treated as success: %v", err)
	}
}

func TestListStates(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/states" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode([]map[string]interface{}{
			{"entity_id": "input_boolean.guest_mode", "state": "unavailable"},
			{"entity_id": "sensor.temperature", "state": "21.5"},
		})
	}))
	defer server.Close()

	client := NewClient(server.URL)
	states, err := client.ListStates(context.Background(), "token")
	if err != nil {
		t.Fatalf("ListStates: %v", err)
	}
	if len(states) != 2 || states[0].State != "unavailable" {
		t.Fatalf("states = %#v", states)
	}
}
