package haclient

import (
	"context"
	"encoding/json"
	"errors"
)

// ErrEntityRegistryUnsupported is returned when the connected Home Assistant
// does not expose the entity registry WebSocket commands. Callers must not
// treat it as a transient failure or assume an entry was removed.
var ErrEntityRegistryUnsupported = errors.New("home assistant entity registry API is not available")

// ListEntityRegistry returns every entry in the Home Assistant entity registry.
// The command requires an administrator session.
func (c *Client) ListEntityRegistry(
	ctx context.Context, token string,
) ([]EntityRegistryEntry, error) {
	result, code, err := c.sendWebSocketCommandWithCode(
		ctx, token, "config/entity_registry/list", nil,
	)
	if err != nil {
		if code == "unknown_command" || code == "not_supported" {
			return nil, ErrEntityRegistryUnsupported
		}
		return nil, err
	}

	var entries []EntityRegistryEntry
	if err := json.Unmarshal(result, &entries); err != nil {
		return nil, &Error{
			Type:    ErrorTypeInvalidResponse,
			Message: "failed to parse entity registry",
			Err:     err,
		}
	}
	return entries, nil
}

// RemoveEntityRegistryEntry deletes a single entity registry entry.
// A missing entry is treated as success so the call is idempotent.
func (c *Client) RemoveEntityRegistryEntry(
	ctx context.Context, token, entityID string,
) error {
	_, code, err := c.sendWebSocketCommandWithCode(
		ctx,
		token,
		"config/entity_registry/remove",
		map[string]interface{}{"entity_id": entityID},
	)
	if err != nil {
		if code == "not_found" {
			return nil
		}
		if code == "unknown_command" || code == "not_supported" {
			return ErrEntityRegistryUnsupported
		}
		return err
	}
	return nil
}

// ListStates returns the current state of every entity in Home Assistant.
func (c *Client) ListStates(ctx context.Context, token string) ([]EntityState, error) {
	var states []EntityState
	if err := c.getJSON(ctx, token, "/api/states", &states); err != nil {
		return nil, err
	}
	return states, nil
}
