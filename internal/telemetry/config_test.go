package telemetry

import (
	"strings"
	"testing"
	"time"
)

func TestConfigFromEnvDefaultsDisabled(t *testing.T) {
	cfg, err := ConfigFromEnv(func(string) string { return "" })
	if err != nil {
		t.Fatalf("ConfigFromEnv: %v", err)
	}
	if cfg.Enabled {
		t.Fatal("tracing must be disabled by default")
	}
	if cfg.Protocol != ProtocolGRPC || cfg.SamplerRatio != defaultSamplerRatio || cfg.MaxQueueSize != defaultMaxQueueSize || cfg.MaxExportBatch != defaultMaxExportBatch {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
}

func TestConfigValidationAndSupportedEnvironment(t *testing.T) {
	env := map[string]string{
		"TELEMETRY_TRACES_ENABLED":               "true",
		"TELEMETRY_TRACES_PROTOCOL":              "http/protobuf",
		"TELEMETRY_TRACES_ENDPOINT":              "https://collector.example/v1/traces",
		"TELEMETRY_TRACES_SAMPLER_RATIO":         "0.25",
		"TELEMETRY_TRACES_MAX_QUEUE_SIZE":        "100",
		"TELEMETRY_TRACES_MAX_EXPORT_BATCH_SIZE": "20",
		"TELEMETRY_TRACES_BATCH_TIMEOUT":         "2s",
		"TELEMETRY_TRACES_EXPORT_TIMEOUT":        "3s",
		"TELEMETRY_TRACES_SHUTDOWN_TIMEOUT":      "4s",
		"OTEL_TRACES_SAMPLER":                    "always_on",
	}
	cfg, err := ConfigFromEnv(func(key string) string { return env[key] })
	if err != nil {
		t.Fatalf("ConfigFromEnv: %v", err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if cfg.Protocol != ProtocolHTTPProtobuf || cfg.SamplerRatio != 0.25 || cfg.MaxQueueSize != 100 || cfg.MaxExportBatch != 20 || cfg.BatchTimeout != 2*time.Second || cfg.ShutdownTimeout != 4*time.Second {
		t.Fatalf("unexpected configuration: %+v", cfg)
	}
}

func TestConfigRejectsUnsafeOrUnboundedValues(t *testing.T) {
	base := DefaultConfig()
	base.Enabled = true
	base.Endpoint = "https://collector.example:4317"
	base.Protocol = ProtocolGRPC
	cases := []struct {
		name string
		edit func(*Config)
	}{
		{"unknown protocol", func(c *Config) { c.Protocol = "http/json" }},
		{"empty endpoint", func(c *Config) { c.Endpoint = "" }},
		{"credentials in endpoint", func(c *Config) { c.Endpoint = "https://user:pass@collector.example" }},
		{"query in endpoint", func(c *Config) { c.Endpoint = "https://collector.example?token=secret" }},
		{"plaintext not opted in", func(c *Config) { c.Endpoint = "http://collector.example:4317" }},
		{"https with insecure opt-in", func(c *Config) { c.Insecure = true }},
		{"http without path", func(c *Config) { c.Protocol = ProtocolHTTPProtobuf; c.Endpoint = "https://collector.example" }},
		{"ratio low", func(c *Config) { c.SamplerRatio = -0.1 }},
		{"ratio high", func(c *Config) { c.SamplerRatio = 1.1 }},
		{"queue zero", func(c *Config) { c.MaxQueueSize = 0 }},
		{"batch exceeds queue", func(c *Config) { c.MaxQueueSize = 10; c.MaxExportBatch = 11 }},
		{"nonpositive export timeout", func(c *Config) { c.ExportTimeout = 0 }},
		{"excessive shutdown timeout", func(c *Config) { c.ShutdownTimeout = 2 * time.Minute }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := base
			tc.edit(&cfg)
			if err := cfg.Validate(); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
	base.Endpoint = "http://collector.example:4317"
	base.Insecure = true
	if err := base.Validate(); err != nil {
		t.Fatalf("explicit insecure test opt-in should validate: %v", err)
	}
}

func TestConfigFromEnvRejectsMalformedValuesWithoutEchoingThem(t *testing.T) {
	cfg, err := ConfigFromEnv(func(key string) string {
		if key == "TELEMETRY_TRACES_BATCH_TIMEOUT" {
			return "secret-token-not-a-duration"
		}
		return ""
	})
	if err == nil {
		t.Fatal("expected parse error")
	}
	if strings.Contains(err.Error(), "secret-token-not-a-duration") {
		t.Fatalf("error leaked raw value: %v", err)
	}
	if cfg.Enabled {
		t.Fatal("disabled config must remain disabled")
	}
}
