package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/przemekhys/homeassistant-operator/internal/haclient"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func main() {
	var kubeconfig, namespace, endpoint string
	flag.StringVar(&kubeconfig, "kubeconfig", "", "isolated test kubeconfig")
	flag.StringVar(&namespace, "namespace", "", "fixture namespace")
	flag.StringVar(&endpoint, "endpoint", "", "temporary source HA endpoint")
	flag.Parse()
	if kubeconfig == "" || namespace == "" || endpoint == "" {
		fmt.Fprintln(os.Stderr, "kubeconfig, namespace, and endpoint are required")
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	config, err := clientcmd.BuildConfigFromFlags("", kubeconfig)
	if err != nil {
		fail(err)
	}
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		fail(err)
	}
	kube, err := client.New(config, client.Options{Scheme: scheme})
	if err != nil {
		fail(err)
	}
	token, err := haclient.NewClient(endpoint).PerformBootstrap(ctx, "migration-fixture", "fixture-password-not-secret", "Migration Fixture", "en", &haclient.BootstrapOptions{CreateLongLivedToken: true})
	if err != nil || token == "" {
		fail(fmt.Errorf("bootstrap source failed"))
	}
	targetToken, err := haclient.NewClient(endpoint).CreateLongLivedToken(ctx, token, &haclient.LongLivedTokenRequest{ClientName: "migration-target-verification", Lifespan: 365})
	if err != nil || targetToken == nil || targetToken.Token == "" || targetToken.Token == token {
		fail(fmt.Errorf("create independent target verification credential failed"))
	}
	flow, err := postJSON(ctx, endpoint+"/api/config/config_entries/flow", token, map[string]interface{}{"handler": "local_todo"})
	if err != nil {
		fail(fmt.Errorf("start local todo flow: %w", err))
	}
	var result struct {
		FlowID string `json:"flow_id"`
	}
	if json.Unmarshal(flow, &result) != nil || result.FlowID == "" {
		fail(fmt.Errorf("invalid local todo flow"))
	}
	if _, err := postJSON(ctx, endpoint+"/api/config/config_entries/flow/"+result.FlowID, token, map[string]interface{}{"todo_list_name": "Fixture Todo"}); err != nil {
		fail(fmt.Errorf("configure local todo flow: %w", err))
	}
	if _, err := postJSON(ctx, endpoint+"/api/services/todo/add_item", token, map[string]interface{}{"entity_id": "todo.fixture_todo", "item": "migration fixture item"}); err != nil {
		fail(fmt.Errorf("create local todo item: %w", err))
	}
	if _, err := haclient.NewClient(endpoint).SendWebSocketCommand(ctx, token, "backup/config/update", map[string]interface{}{
		"create_backup": map[string]interface{}{
			"agent_ids":        []string{"backup.local"},
			"include_database": true,
			"password":         "fixture-recovery-key",
		},
		"agents": map[string]interface{}{
			"backup.local": map[string]interface{}{
				"protected": true,
			},
		},
	}); err != nil {
		fail(fmt.Errorf("configure source backup: %w", err))
	}
	agents, err := haclient.NewClient(endpoint).ListBackupAgents(ctx, token)
	if err != nil {
		fail(fmt.Errorf("read source backup agents: %w", err))
	}
	found := false
	for _, agent := range agents {
		if agent.ID == "backup.local" {
			found = true
		}
	}
	if !found {
		fail(fmt.Errorf("fixture backup agent is not registered"))
	}
	writeSecret(ctx, kube, namespace, "ha-source-token", "token", []byte(token))
	writeSecret(ctx, kube, namespace, "ha-target-verification-token", "token", []byte(targetToken.Token))
	writeSecret(ctx, kube, namespace, "ha-recovery-key", "key", []byte("fixture-recovery-key"))
}

func postJSON(ctx context.Context, url, token string, input interface{}) (json.RawMessage, error) {
	body, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	data, _ := io.ReadAll(response.Body)
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d", response.StatusCode)
	}
	return data, nil
}

func writeSecret(ctx context.Context, kube client.Client, namespace, name, key string, value []byte) {
	secret := &corev1.Secret{}
	if err := kube.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, secret); err != nil {
		fail(err)
	}
	secret.Data = map[string][]byte{key: value}
	if err := kube.Update(ctx, secret); err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
