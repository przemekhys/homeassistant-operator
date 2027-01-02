// Package telemetry provides optional, bounded OpenTelemetry tracing for the
// operator. When disabled it installs no exporter and has no network path.
package telemetry

import (
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	ProtocolGRPC         = "grpc"
	ProtocolHTTPProtobuf = "http/protobuf"

	defaultSamplerRatio     = 0.1
	defaultMaxQueueSize     = 2048
	defaultMaxExportBatch   = 512
	defaultBatchTimeout     = 5 * time.Second
	defaultExportTimeout    = 5 * time.Second
	defaultShutdownTimeout  = 5 * time.Second
	maxQueueSize            = 100000
	maxExportBatchSize      = maxQueueSize
	maxBatchTimeout         = 5 * time.Minute
	maxExportTimeout        = 2 * time.Minute
	maxShutdownTimeout      = 1 * time.Minute
	maxEndpointLength       = 2048
	maxCredentialFileLength = 8192
)

// Config is the explicitly supported tracing configuration. It is translated
// into SDK options directly; arbitrary OTEL_* variables are not part of this
// contract.
type Config struct {
	Enabled         bool
	Protocol        string
	Endpoint        string
	TLSCAFile       string
	AuthHeaderFile  string
	Insecure        bool
	SamplerRatio    float64
	MaxQueueSize    int
	MaxExportBatch  int
	BatchTimeout    time.Duration
	ExportTimeout   time.Duration
	ShutdownTimeout time.Duration
}

// DefaultConfig returns a disabled configuration with bounded defaults.
func DefaultConfig() Config {
	return Config{
		Protocol:        ProtocolGRPC,
		SamplerRatio:    defaultSamplerRatio,
		MaxQueueSize:    defaultMaxQueueSize,
		MaxExportBatch:  defaultMaxExportBatch,
		BatchTimeout:    defaultBatchTimeout,
		ExportTimeout:   defaultExportTimeout,
		ShutdownTimeout: defaultShutdownTimeout,
	}
}

// ConfigFromEnv reads only the operator's own TELEMETRY_TRACES_* settings. An
// empty gateway is parsed as unset. Unknown or unrelated OTEL_* variables are
// deliberately ignored.
func ConfigFromEnv(getenv func(string) string) (Config, error) {
	cfg := DefaultConfig()
	if getenv == nil {
		return cfg, nil
	}
	parseBool := func(key string, dst *bool) error {
		raw := strings.TrimSpace(getenv(key))
		if raw == "" {
			return nil
		}
		value, err := strconv.ParseBool(raw)
		if err != nil {
			return fmt.Errorf("%s must be a boolean", key)
		}
		*dst = value
		return nil
	}
	if err := parseBool("TELEMETRY_TRACES_ENABLED", &cfg.Enabled); err != nil {
		return cfg, err
	}
	if raw := strings.TrimSpace(getenv("TELEMETRY_TRACES_PROTOCOL")); raw != "" {
		cfg.Protocol = raw
	}
	if raw := strings.TrimSpace(getenv("TELEMETRY_TRACES_ENDPOINT")); raw != "" {
		cfg.Endpoint = raw
	}
	cfg.TLSCAFile = strings.TrimSpace(getenv("TELEMETRY_TRACES_TLS_CA_FILE"))
	cfg.AuthHeaderFile = strings.TrimSpace(getenv("TELEMETRY_TRACES_AUTH_HEADER_FILE"))
	if raw := strings.TrimSpace(getenv("TELEMETRY_TRACES_INSECURE")); raw != "" {
		value, err := strconv.ParseBool(raw)
		if err != nil {
			return cfg, fmt.Errorf("TELEMETRY_TRACES_INSECURE must be a boolean")
		}
		cfg.Insecure = value
	}
	parseFloat := func(key string, dst *float64) error {
		raw := strings.TrimSpace(getenv(key))
		if raw == "" {
			return nil
		}
		value, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return fmt.Errorf("%s must be a number", key)
		}
		*dst = value
		return nil
	}
	parseInt := func(key string, dst *int) error {
		raw := strings.TrimSpace(getenv(key))
		if raw == "" {
			return nil
		}
		value, err := strconv.Atoi(raw)
		if err != nil {
			return fmt.Errorf("%s must be an integer", key)
		}
		*dst = value
		return nil
	}
	parseDuration := func(key string, dst *time.Duration) error {
		raw := strings.TrimSpace(getenv(key))
		if raw == "" {
			return nil
		}
		value, err := time.ParseDuration(raw)
		if err != nil {
			return fmt.Errorf("%s must be a duration", key)
		}
		*dst = value
		return nil
	}
	if err := parseFloat("TELEMETRY_TRACES_SAMPLER_RATIO", &cfg.SamplerRatio); err != nil {
		return cfg, err
	}
	if err := parseInt("TELEMETRY_TRACES_MAX_QUEUE_SIZE", &cfg.MaxQueueSize); err != nil {
		return cfg, err
	}
	if err := parseInt("TELEMETRY_TRACES_MAX_EXPORT_BATCH_SIZE", &cfg.MaxExportBatch); err != nil {
		return cfg, err
	}
	if err := parseDuration("TELEMETRY_TRACES_BATCH_TIMEOUT", &cfg.BatchTimeout); err != nil {
		return cfg, err
	}
	if err := parseDuration("TELEMETRY_TRACES_EXPORT_TIMEOUT", &cfg.ExportTimeout); err != nil {
		return cfg, err
	}
	if err := parseDuration("TELEMETRY_TRACES_SHUTDOWN_TIMEOUT", &cfg.ShutdownTimeout); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// Validate rejects unsafe or unbounded enabled configurations. Disabled
// configurations are always valid so an opt-out install never depends on
// tracing prerequisites.
func (c Config) Validate() error {
	if !c.Enabled {
		return nil
	}
	if c.Protocol != ProtocolGRPC && c.Protocol != ProtocolHTTPProtobuf {
		return fmt.Errorf("telemetry traces protocol must be grpc or http/protobuf")
	}
	if c.Endpoint == "" || len(c.Endpoint) > maxEndpointLength {
		return fmt.Errorf("telemetry traces endpoint must be set and reasonably sized")
	}
	parsed, err := url.Parse(c.Endpoint)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return fmt.Errorf("telemetry traces endpoint must be a URL/host without credentials, query or fragment")
	}
	if c.Protocol == ProtocolHTTPProtobuf {
		if parsed.Scheme == "" || parsed.Path == "" || parsed.Path == "/" {
			return fmt.Errorf("telemetry traces http/protobuf endpoint requires scheme and trace path such as /v1/traces")
		}
	}
	if parsed.Scheme != "" && parsed.Scheme != "http" && parsed.Scheme != "https" {
		return fmt.Errorf("telemetry traces endpoint scheme must be http or https")
	}
	if !c.Insecure {
		if parsed.Scheme != "https" {
			return fmt.Errorf("telemetry traces endpoint must use https unless insecure test opt-in is enabled")
		}
	} else if parsed.Scheme == "https" {
		return fmt.Errorf("telemetry traces insecure opt-in conflicts with https endpoint")
	}
	if c.SamplerRatio < 0 || c.SamplerRatio > 1 || math.IsNaN(c.SamplerRatio) || math.IsInf(c.SamplerRatio, 0) {
		return fmt.Errorf("telemetry traces sampler ratio must be between 0 and 1")
	}
	if c.MaxQueueSize <= 0 || c.MaxQueueSize > maxQueueSize {
		return fmt.Errorf("telemetry traces max queue size is outside supported bounds")
	}
	if c.MaxExportBatch <= 0 || c.MaxExportBatch > maxExportBatchSize || c.MaxExportBatch > c.MaxQueueSize {
		return fmt.Errorf("telemetry traces export batch size must be positive and not exceed the queue size")
	}
	if c.BatchTimeout < time.Millisecond || c.BatchTimeout > maxBatchTimeout {
		return fmt.Errorf("telemetry traces batch timeout is outside supported bounds")
	}
	if c.ExportTimeout <= 0 || c.ExportTimeout > maxExportTimeout {
		return fmt.Errorf("telemetry traces export timeout is outside supported bounds")
	}
	if c.ShutdownTimeout <= 0 || c.ShutdownTimeout > maxShutdownTimeout {
		return fmt.Errorf("telemetry traces shutdown timeout is outside supported bounds")
	}
	return nil
}
