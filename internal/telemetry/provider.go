package telemetry

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/go-logr/logr"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"google.golang.org/grpc/credentials"
)

// ResourceConfig identifies the process without including user resource names.
type ResourceConfig struct {
	ServiceName    string
	ServiceVersion string
	InstanceID     string
}

// Provider owns the tracer provider and its bounded shutdown lifecycle.
type Provider struct {
	provider        *sdktrace.TracerProvider
	shutdownTimeout time.Duration
	disabled        bool
}

// NewProvider builds an OTLP trace exporter only when enabled. It never
// connects to an unavailable collector during startup and never blocks readiness.
func NewProvider(ctx context.Context, cfg Config, res ResourceConfig, log logr.Logger) (*Provider, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if !cfg.Enabled {
		return &Provider{disabled: true, shutdownTimeout: cfg.ShutdownTimeout}, nil
	}
	if log.GetSink() == nil {
		log = logr.Discard()
	}
	headers, err := loadAuthHeader(cfg.AuthHeaderFile)
	if err != nil {
		return nil, err
	}
	tlsConfig, err := buildTLSConfig(cfg)
	if err != nil {
		return nil, err
	}
	exporter, err := buildExporter(ctx, cfg, headers, tlsConfig)
	if err != nil {
		return nil, fmt.Errorf("build trace exporter failed")
	}
	if res.ServiceName == "" {
		res.ServiceName = "homeassistant-operator"
	}
	if res.InstanceID == "" {
		res.InstanceID = "unknown"
	}
	resAttrs := []attribute.KeyValue{
		attribute.String("service.name", res.ServiceName),
		attribute.String("service.version", res.ServiceVersion),
		attribute.String("service.instance.id", res.InstanceID),
	}
	limits := sdktrace.SpanLimits{
		AttributeValueLengthLimit:   MaxTraceAttributeValueLength,
		AttributeValueDepthLimit:    4,
		AttributeCountLimit:         64,
		EventCountLimit:             8,
		LinkCountLimit:              8,
		AttributePerEventCountLimit: 8,
		AttributePerLinkCountLimit:  8,
	}
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithResource(resource.NewWithAttributes("", resAttrs...)),
		sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(cfg.SamplerRatio))),
		sdktrace.WithRawSpanLimits(limits),
		sdktrace.WithBatcher(exporter,
			sdktrace.WithMaxQueueSize(cfg.MaxQueueSize),
			sdktrace.WithMaxExportBatchSize(cfg.MaxExportBatch),
			sdktrace.WithBatchTimeout(cfg.BatchTimeout),
			sdktrace.WithExportTimeout(cfg.ExportTimeout),
		),
	)
	otel.SetErrorHandler(&rateLimitedErrorHandler{log: log})
	return &Provider{provider: tp, shutdownTimeout: cfg.ShutdownTimeout}, nil
}

func loadAuthHeader(path string) (map[string]string, error) {
	if path == "" {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read telemetry authorization header")
	}
	if len(data) == 0 || len(data) > maxCredentialFileLength {
		return nil, fmt.Errorf("telemetry authorization header file is empty or too large")
	}
	value := strings.TrimSpace(string(data))
	if value == "" || strings.ContainsAny(value, "\r\n") {
		return nil, fmt.Errorf("telemetry authorization header value is invalid")
	}
	return map[string]string{"Authorization": value}, nil
}

func buildTLSConfig(cfg Config) (*tls.Config, error) {
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if cfg.TLSCAFile == "" {
		return tlsConfig, nil
	}
	data, err := os.ReadFile(cfg.TLSCAFile)
	if err != nil {
		return nil, fmt.Errorf("read telemetry CA bundle")
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(data) {
		return nil, fmt.Errorf("telemetry CA bundle contains no certificates")
	}
	tlsConfig.RootCAs = pool
	return tlsConfig, nil
}

func buildExporter(ctx context.Context, cfg Config, headers map[string]string, tlsConfig *tls.Config) (sdktrace.SpanExporter, error) {
	switch cfg.Protocol {
	case ProtocolGRPC:
		opts := []otlptracegrpc.Option{
			otlptracegrpc.WithTimeout(cfg.ExportTimeout),
		}
		if strings.Contains(cfg.Endpoint, "://") {
			opts = append(opts, otlptracegrpc.WithEndpointURL(cfg.Endpoint))
		} else {
			opts = append(opts, otlptracegrpc.WithEndpoint(cfg.Endpoint))
		}
		if cfg.Insecure {
			opts = append(opts, otlptracegrpc.WithInsecure())
		} else {
			opts = append(opts, otlptracegrpc.WithTLSCredentials(credentials.NewTLS(tlsConfig)))
		}
		// Always set headers explicitly so unrelated OTEL_EXPORTER_OTLP_* env
		// variables cannot silently inject headers or credentials.
		opts = append(opts, otlptracegrpc.WithHeaders(headers))
		return otlptracegrpc.New(ctx, opts...)
	case ProtocolHTTPProtobuf:
		opts := []otlptracehttp.Option{
			otlptracehttp.WithEndpointURL(cfg.Endpoint),
			otlptracehttp.WithTimeout(cfg.ExportTimeout),
		}
		if cfg.Insecure {
			opts = append(opts, otlptracehttp.WithInsecure())
		} else {
			opts = append(opts, otlptracehttp.WithTLSClientConfig(tlsConfig))
		}
		// Always set headers explicitly so unrelated OTEL_EXPORTER_OTLP_* env
		// variables cannot silently inject headers or credentials.
		opts = append(opts, otlptracehttp.WithHeaders(headers))
		return otlptracehttp.New(ctx, opts...)
	default:
		return nil, fmt.Errorf("unsupported telemetry traces protocol")
	}
}

// TracerProvider exposes the provider for installation in main.
func (p *Provider) TracerProvider() *sdktrace.TracerProvider {
	if p == nil {
		return nil
	}
	return p.provider
}

// Enabled reports whether an exporter is active.
func (p *Provider) Enabled() bool { return p != nil && !p.disabled && p.provider != nil }

// Shutdown flushes with a fresh bounded context so a canceled process context
// cannot prevent the timeout from being applied. It returns a safe error.
func (p *Provider) Shutdown() error {
	if p == nil || p.disabled || p.provider == nil {
		return nil
	}
	timeout := p.shutdownTimeout
	if timeout <= 0 {
		timeout = defaultShutdownTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	err := p.provider.Shutdown(ctx)
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("telemetry shutdown timed out")
	}
	if err != nil {
		return fmt.Errorf("telemetry shutdown failed")
	}
	return nil
}

type rateLimitedErrorHandler struct {
	log  logr.Logger
	mu   sync.Mutex
	last time.Time
}

func (h *rateLimitedErrorHandler) Handle(err error) {
	if err == nil {
		return
	}
	h.mu.Lock()
	now := time.Now()
	if !h.last.IsZero() && now.Sub(h.last) < 30*time.Second {
		h.mu.Unlock()
		return
	}
	h.last = now
	h.mu.Unlock()
	// Never forward the raw exporter error: it may include endpoint or headers.
	if h.log.GetSink() != nil {
		h.log.Info("telemetry export failed", "event", "telemetry_export_failed", "errorReason", errReason(err))
	}
}
