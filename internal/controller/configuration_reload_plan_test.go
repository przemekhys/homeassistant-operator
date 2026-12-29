/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package controller

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
)

func TestPlanConfigReload(t *testing.T) {
	tests := []struct {
		name        string
		oldConfig   string
		newConfig   string
		wantRestart bool
		wantActions []string
		wantErr     bool
	}{
		{
			name:      "identical configuration needs no action",
			oldConfig: "homeassistant:\n  name: Home\nautomation: !include automations.yaml\n",
			newConfig: "homeassistant:\n  name: Home\nautomation: !include automations.yaml\n",
		},
		{
			name:      "comment-only change needs no action",
			oldConfig: "homeassistant:\n  name: Home\n",
			newConfig: "homeassistant:\n  name: Home\n# a comment\n",
		},
		{
			name:        "adding automation reloads automation",
			oldConfig:   "homeassistant:\n  name: Home\n",
			newConfig:   "homeassistant:\n  name: Home\nautomation: !include automations.yaml\n",
			wantActions: []string{"automation.reload"},
		},
		{
			name:        "adding an input helper reloads its domain",
			oldConfig:   "homeassistant:\n  name: Home\n",
			newConfig:   "homeassistant:\n  name: Home\ninput_boolean:\n  guest: {}\n",
			wantActions: []string{"input_boolean.reload"},
		},
		{
			name:        "adding an input button reloads its domain",
			oldConfig:   "homeassistant:\n  name: Home\n",
			newConfig:   "homeassistant:\n  name: Home\ninput_button:\n  doorbell: {}\n",
			wantActions: []string{"input_button.reload"},
		},
		{
			name:        "editing an existing template section uses reload_all",
			oldConfig:   "homeassistant:\n  name: Home\ntemplate:\n  - sensor: []\n",
			newConfig:   "homeassistant:\n  name: Home\ntemplate:\n  - sensor:\n      - name: Guest\n",
			wantActions: []string{"homeassistant.reload_all"},
		},
		{
			name:        "editing an existing group section uses reload_all",
			oldConfig:   "homeassistant:\n  name: Home\ngroup:\n  all_lights: {}\n",
			newConfig:   "homeassistant:\n  name: Home\ngroup:\n  all_lights:\n    entities: []\n",
			wantActions: []string{"homeassistant.reload_all"},
		},
		{
			name:        "adding the first template section requires restart",
			oldConfig:   "homeassistant:\n  name: Home\n",
			newConfig:   "homeassistant:\n  name: Home\ntemplate:\n  - sensor: []\n",
			wantRestart: true,
		},
		{
			name:        "adding the first group section requires restart",
			oldConfig:   "homeassistant:\n  name: Home\n",
			newConfig:   "homeassistant:\n  name: Home\ngroup:\n  all_lights: {}\n",
			wantRestart: true,
		},
		{
			name:        "empty template section is still a first load",
			oldConfig:   "homeassistant:\n  name: Home\ntemplate: []\n",
			newConfig:   "homeassistant:\n  name: Home\ntemplate:\n  - sensor: []\n",
			wantRestart: true,
		},
		{
			name:        "reload_all coalesces narrower helper reloads",
			oldConfig:   "homeassistant:\n  name: Home\nautomation: []\ntemplate:\n  - sensor: []\n",
			newConfig:   "homeassistant:\n  name: Home\nautomation:\n  - alias: Guest\ntemplate:\n  - sensor:\n      - name: Guest\n",
			wantActions: []string{"homeassistant.reload_all"},
		},
		{
			name:        "location-only homeassistant change reloads core config",
			oldConfig:   "homeassistant:\n  name: Home\n  latitude: 52.0\n",
			newConfig:   "homeassistant:\n  name: Home\n  latitude: 51.0\n",
			wantActions: []string{"homeassistant.reload_core_config"},
		},
		{
			name:        "customize reloads core config",
			oldConfig:   "homeassistant:\n  name: Home\n  customize:\n    light.a:\n      friendly_name: A\n",
			newConfig:   "homeassistant:\n  name: Home\n  customize:\n    light.a:\n      friendly_name: B\n",
			wantActions: []string{"homeassistant.reload_core_config"},
		},
		{
			name:        "homeassistant name requires restart",
			oldConfig:   "homeassistant:\n  name: Home\n",
			newConfig:   "homeassistant:\n  name: Renamed\n",
			wantRestart: true,
		},
		{
			name:        "homeassistant time_zone requires restart",
			oldConfig:   "homeassistant:\n  name: Home\n  time_zone: Europe/Warsaw\n",
			newConfig:   "homeassistant:\n  name: Home\n  time_zone: Europe/London\n",
			wantRestart: true,
		},
		{
			name:        "homeassistant auth_providers require restart",
			oldConfig:   "homeassistant:\n  name: Home\n",
			newConfig:   "homeassistant:\n  name: Home\n  auth_providers:\n    - type: trusted_networks\n",
			wantRestart: true,
		},
		{
			name:        "adding an integration without reload service restarts",
			oldConfig:   "homeassistant:\n  name: Home\n",
			newConfig:   "homeassistant:\n  name: Home\nmqtt:\n  broker: localhost\n",
			wantRestart: true,
		},
		{
			name:        "adding default trusted proxies restarts on the YAML path",
			oldConfig:   "homeassistant:\n  name: Home\n",
			newConfig:   "homeassistant:\n  name: Home\nhttp:\n  use_x_forwarded_for: true\n  trusted_proxies:\n    - 10.0.0.0/8\n",
			wantRestart: true,
		},
		{
			name:        "changing trusted_proxies restarts on the YAML path",
			oldConfig:   "http:\n  trusted_proxies:\n    - 10.0.0.0/8\n",
			newConfig:   "http:\n  trusted_proxies:\n    - 10.0.0.0/8\n    - 192.168.0.0/16\n",
			wantRestart: true,
		},
		{
			name:        "changing TLS settings restarts",
			oldConfig:   "http:\n  ssl_certificate: /ssl/cert.pem\n",
			newConfig:   "http:\n  ssl_certificate: /ssl/new.pem\n",
			wantRestart: true,
		},
		{
			name:        "logger changes require restart",
			oldConfig:   "homeassistant:\n  name: Home\nlogger:\n  default: warning\n",
			newConfig:   "homeassistant:\n  name: Home\nlogger:\n  default: debug\n",
			wantRestart: true,
		},
		{
			name:        "package changes require restart",
			oldConfig:   "homeassistant:\n  name: Home\n  packages: {}\n",
			newConfig:   "homeassistant:\n  name: Home\n  packages:\n    guest:\n      input_boolean:\n        occupied: {}\n",
			wantRestart: true,
		},
		{
			name:        "auth_mfa_modules changes require restart",
			oldConfig:   "homeassistant:\n  name: Home\n",
			newConfig:   "homeassistant:\n  name: Home\n  auth_mfa_modules:\n    - type: totp\n",
			wantRestart: true,
		},
		{
			name:        "secret tag change reloads its domain",
			oldConfig:   "homeassistant:\n  name: Home\ninput_boolean:\n  guest:\n    name: guest_name\n",
			newConfig:   "homeassistant:\n  name: Home\ninput_boolean:\n  guest:\n    name: !secret guest_name\n",
			wantActions: []string{"input_boolean.reload"},
		},
		{
			name:      "mapping order and flow style are presentation only",
			oldConfig: "homeassistant:\n  name: Home\ninput_boolean:\n  a: {}\n  b: {}\n",
			newConfig: "homeassistant:\n  name: Home\ninput_boolean: {b: {}, a: {}}\n",
		},
		{
			name:      "malformed YAML falls back to restart",
			oldConfig: "homeassistant:\n  name: Home\n  bad: [unclosed",
			newConfig: "homeassistant:\n  name: Home\n",
			wantErr:   true,
			// restart is asserted below; it is the safe fallback on error.
			wantRestart: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			plan, err := planConfigReload(tc.oldConfig, tc.newConfig)
			if (err != nil) != tc.wantErr {
				t.Fatalf("planConfigReload error = %v, wantErr %v", err, tc.wantErr)
			}
			if plan.Restart != tc.wantRestart {
				t.Fatalf("Restart = %v, want %v (reason %q)", plan.Restart, tc.wantRestart, plan.Reason)
			}
			got := make([]string, len(plan.Actions))
			for i, action := range plan.Actions {
				got[i] = action.Service
			}
			if len(got) != len(tc.wantActions) {
				t.Fatalf("actions = %v, want %v", got, tc.wantActions)
			}
			for i := range got {
				if got[i] != tc.wantActions[i] {
					t.Fatalf("actions = %v, want %v", got, tc.wantActions)
				}
			}
		})
	}
}

func TestCanonicalYAMLNodeSizeIsBounded(t *testing.T) {
	const depth = 40
	var input strings.Builder
	input.WriteString("root: ")
	for range depth {
		input.WriteString("{n: ")
	}
	input.WriteString("value")
	for range depth {
		input.WriteString("}")
	}
	input.WriteString("\n")

	_, doc, err := parseConfigDocument(input.String())
	if err != nil {
		t.Fatalf("parseConfigDocument() error = %v", err)
	}
	sections := canonicalConfigSections(doc)
	fingerprint, ok := sections["root"]
	if !ok {
		t.Fatal("canonicalConfigSections() did not return the root section")
	}
	if len(fingerprint) > 256 {
		t.Fatalf("canonical fingerprint grew to %d bytes for %d nested levels", len(fingerprint), depth)
	}
}

func TestWaitForConfigChecksum(t *testing.T) {
	ha := &hav1.HomeAssistant{ObjectMeta: metav1.ObjectMeta{Name: "home", Namespace: "default"}}

	t.Run("waits until the pod file matches", func(t *testing.T) {
		calls := 0
		r := &HomeAssistantConfigurationReconciler{
			ChecksumReader: func(_ context.Context, namespace, pod string) (string, error) {
				calls++
				if namespace != "default" || pod != "home-0" {
					t.Fatalf("unexpected checksum target %s/%s", namespace, pod)
				}
				if calls < 3 {
					return "old", nil
				}
				return "expected", nil
			},
		}

		attempts, err := r.waitForConfigChecksum(context.Background(), ha, "expected", 5, time.Millisecond)
		if err != nil {
			t.Fatalf("waitForConfigChecksum returned error: %v", err)
		}
		if attempts != 3 {
			t.Fatalf("attempts = %d, want 3", attempts)
		}
	})

	t.Run("times out while checksum never matches", func(t *testing.T) {
		r := &HomeAssistantConfigurationReconciler{
			ChecksumReader: func(context.Context, string, string) (string, error) {
				return "stale", nil
			},
		}
		if _, err := r.waitForConfigChecksum(context.Background(), ha, "expected", 2, time.Millisecond); err == nil {
			t.Fatal("expected checksum timeout error")
		}
	})

	t.Run("retries transient exec errors", func(t *testing.T) {
		calls := 0
		r := &HomeAssistantConfigurationReconciler{
			ChecksumReader: func(context.Context, string, string) (string, error) {
				calls++
				if calls == 1 {
					return "", errors.New("pod not ready")
				}
				return "expected", nil
			},
		}
		attempts, err := r.waitForConfigChecksum(context.Background(), ha, "expected", 3, time.Millisecond)
		if err != nil {
			t.Fatalf("waitForConfigChecksum returned error: %v", err)
		}
		if attempts != 2 {
			t.Fatalf("attempts = %d, want 2", attempts)
		}
	})

	t.Run("nil reader skips verification", func(t *testing.T) {
		r := &HomeAssistantConfigurationReconciler{}
		attempts, err := r.waitForConfigChecksum(context.Background(), ha, "expected", 3, time.Millisecond)
		if err != nil {
			t.Fatalf("waitForConfigChecksum returned error: %v", err)
		}
		if attempts != 0 {
			t.Fatalf("attempts = %d, want 0", attempts)
		}
	})
}
