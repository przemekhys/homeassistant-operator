package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/przemekhys/homeassistant-operator/internal/haclient"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// bootstrapMigrationFixtureSource prepares a disposable HA source through the
// documented config-entry flow. Values are written only to Kubernetes Secrets;
// callers must not log the returned token or recovery key.
//
//nolint:unused // retained for the optional fixture bootstrap path
func bootstrapMigrationFixtureSource(ctx context.Context, kube client.Client, namespace, endpoint string) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	ha := haclient.NewClient(endpoint)
	token, err := ha.PerformBootstrap(ctx, "migration-fixture", "fixture-password-not-secret", "Migration Fixture", "en", &haclient.BootstrapOptions{CreateLongLivedToken: true})
	if err != nil {
		return fmt.Errorf("bootstrap source: %w", err)
	}
	if token == "" {
		return fmt.Errorf("bootstrap source returned empty token")
	}
	flow, err := ha.SendWebSocketCommand(ctx, token, "config_entries/flow", map[string]interface{}{"handler": "local_todo"})
	if err != nil {
		return fmt.Errorf("start local todo flow: %w", err)
	}
	var step struct {
		FlowID string `json:"flow_id"`
	}
	if err := json.Unmarshal(flow, &step); err != nil || step.FlowID == "" {
		return fmt.Errorf("decode local todo flow")
	}
	if _, err := ha.SendWebSocketCommand(ctx, token, "config_entries/flow/configure", map[string]interface{}{
		"flow_id": step.FlowID,
		"user_input": map[string]interface{}{
			"todo_list_name": "Fixture Todo",
		},
	}); err != nil {
		return fmt.Errorf("configure local todo flow: %w", err)
	}
	if _, err := ha.SendWebSocketCommand(ctx, token, "todo/item/create", map[string]interface{}{
		"entity_id": "todo.fixture_todo",
		"item":      "migration fixture item",
	}); err != nil {
		return fmt.Errorf("create local todo item: %w", err)
	}
	recoveryKey := "fixture-recovery-key"
	for _, update := range []struct {
		name string
		key  string
		data []byte
	}{
		{name: "ha-source-token", key: "token", data: []byte(token)},
		{name: "ha-recovery-key", key: "key", data: []byte(recoveryKey)},
	} {
		secret := &corev1.Secret{}
		if err := kube.Get(ctx, client.ObjectKey{Namespace: namespace, Name: update.name}, secret); err != nil {
			return fmt.Errorf("read fixture secret: %w", err)
		}
		secret.Data = map[string][]byte{update.key: update.data}
		if err := kube.Update(ctx, secret); err != nil {
			return fmt.Errorf("write fixture secret: %w", err)
		}
	}
	return nil
}
