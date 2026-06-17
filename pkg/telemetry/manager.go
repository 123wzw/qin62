package telemetry

import (
	"context"
	"net/http"
	"sync"

	"github.com/lightmesh/lightmesh/pkg/telemetry/metrics"
	"github.com/lightmesh/lightmesh/pkg/telemetry/tracing"
)

type Config struct {
	Metrics  MetricsConfig  `mapstructure:"metrics"`
	Tracing  TracingConfig  `mapstructure:"tracing"`
	Logging  LoggingConfig  `mapstructure:"logging"`
}

type MetricsConfig struct {
	Enabled   bool                       `mapstructure:"enabled"`
	Namespace string                   `mapstructure:"namespace"`
	Subsystem string                   `mapstructure:"subsystem"`
	Prometheus PrometheusConfig         `mapstructure:"prometheus"`
}

type PrometheusConfig struct {
	ConstLabels     map[string]string      `mapstructure:"const_labels"`
	DurationBuckets []float64            `mapstructure:"duration_buckets"`
}

type TracingConfig struct {
	Enabled        bool              `mapstructure:"enabled"`
	ServiceName   string            `mapstructure:"service_name"`
	ServiceVersion string            `mapstructure:"service_version"`
	Environment    string            `mapstructure:"environment"`
	Sampler        SamplerConfig     `mapstructure:"sampler"`
	Jaeger         JaegerConfig      `mapstructure:"jaeger"`
}

type SamplerConfig struct {
	Type              string  `mapstructure:"type"`
	Ratio             float64 `mapstructure:"ratio"`
	ParentBased       bool    `mapstructure:"parent_based"`
	MaxQueueSize      int     `mapstructure:"max_queue_size"`
	MaxExportBatchSize int    `mapstructure:"max_export_batch_size"`
	BatchTimeoutMs    int     `mapstructure:"batch_timeout_ms"`
}

type JaegerConfig struct {
	Endpoint  string `mapstructure:"endpoint"`
	AgentHost string `mapstructure:"agent_host"`
	AgentPort int    `mapstructure:"agent_port"`
	Username  string `mapstructure:"username"`
	Password  string `mapstructure:"password"`
}

type LoggingConfig struct {
	Enabled bool `mapstructure:"enabled"`
}

type Manager struct {
	mu       sync.RWMutex
	config   Config
	metrics  metrics.Metrics
	tracer   tracing.Tracer
	running  bool
}

func NewManager(config Config) *Manager {
	return &Manager{
		config: config,
	}
}

func (m *Manager) Start(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.running {
		return nil
	}

	if m.config.Metrics.Enabled {
		if err := m.initMetrics(); err != nil {
			return err
		}
	}

	if m.config.Tracing.Enabled {
		if err := m.initTracing(); err != nil {
			return err
		}
	}

	m.running = true
	return nil
}

func (m *Manager) initMetrics() error {
	metricsCfg := metrics.Config{
		Namespace:       m.config.Metrics.Namespace,
		Subsystem:       m.config.Metrics.Subsystem,
		ConstLabels:     m.config.Metrics.Prometheus.ConstLabels,
		DurationBuckets: m.config.Metrics.Prometheus.DurationBuckets,
	}

	m.metrics = metrics.NewPrometheusMetrics(metricsCfg)
	if err := m.metrics.Register(); err != nil {
		return err
	}

	return nil
}

func (m *Manager) initTracing() error {
	tracingCfg := tracing.Config{
		ServiceName:    m.config.Tracing.ServiceName,
		ServiceVersion: m.config.Tracing.ServiceVersion,
		Environment:  m.config.Tracing.Environment,
		Sampler: tracing.SamplerConfig{
			Type:              m.config.Tracing.Sampler.Type,
			Ratio:             m.config.Tracing.Sampler.Ratio,
			ParentBased:       m.config.Tracing.Sampler.ParentBased,
			MaxQueueSize:      m.config.Tracing.Sampler.MaxQueueSize,
			MaxExportBatchSize: m.config.Tracing.Sampler.MaxExportBatchSize,
		},
	}

	jaegerCfg := tracing.JaegerConfig{
		Endpoint:  m.config.Tracing.Jaeger.Endpoint,
		AgentHost: m.config.Tracing.Jaeger.AgentHost,
		AgentPort: m.config.Tracing.Jaeger.AgentPort,
		Username:  m.config.Tracing.Jaeger.Username,
		Password:  m.config.Tracing.Jaeger.Password,
	}

	exporter, err := tracing.NewJaegerExporter(jaegerCfg)
	if err != nil {
		return err
	}

	tracer, err := tracing.NewOTLTracer(tracingCfg, exporter)
	if err != nil {
		return err
	}

	m.tracer = tracer
	return nil
}

func (m *Manager) Stop(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.running {
		return nil
	}

	var errs []error

	if m.tracer != nil {
		if err := m.tracer.Shutdown(ctx); err != nil {
			errs = append(errs, err)
		}
	}

	if m.metrics != nil {
		m.metrics.Unregister()
	}

	m.running = false

	if len(errs) > 0 {
		return errs[0]
	}

	return nil
}

func (m *Manager) Reload(config Config) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.config = config

	if m.running {
		if m.metrics != nil {
			m.metrics.Unregister()
		}

		if m.config.Metrics.Enabled {
			if err := m.initMetrics(); err != nil {
				return err
			}
		}

		if m.tracer != nil {
			if err := m.tracer.Shutdown(context.Background()); err != nil {
				return err
			}
		}

		if m.config.Tracing.Enabled {
			if err := m.initTracing(); err != nil {
				return err
			}
		}
	}

	return nil
}

func (m *Manager) Metrics() metrics.Metrics {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.metrics
}

func (m *Manager) Tracer() tracing.Tracer {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.tracer
}

func (m *Manager) MetricsHandler() http.Handler {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if m.metrics != nil {
		return m.metrics.Handler()
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})
}

func (m *Manager) MetricsHTTPMiddleware(service, namespace string) func(http.Handler) http.Handler {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if m.metrics == nil {
		return func(next http.Handler) http.Handler {
			return next
		}
	}

	mw := metrics.NewHTTPMiddleware(m.metrics, service, namespace)
	return mw.Handler
}

func (m *Manager) TracingHTTPMiddleware(service string) func(http.Handler) http.Handler {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if m.tracer == nil {
		return func(next http.Handler) http.Handler {
			return next
		}
	}

	mw := tracing.NewHTTPMiddleware(m.tracer, service)
	return mw.Handler
}

func (m *Manager) IsMetricsEnabled() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.config.Metrics.Enabled
}

func (m *Manager) IsTracingEnabled() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.config.Tracing.Enabled
}

func (m *Manager) IsLoggingEnabled() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.config.Logging.Enabled
}

func (m *Manager) WithContext(ctx context.Context) context.Context {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if m.metrics != nil {
		ctx = metrics.WithContext(ctx, m.metrics)
	}
	if m.tracer != nil {
		ctx = tracing.WithContext(ctx, m.tracer)
	}

	return ctx
}

func DefaultConfig() Config {
	return Config{
		Metrics: MetricsConfig{
			Enabled:   true,
			Namespace: "mesh",
			Prometheus: PrometheusConfig{
				ConstLabels:     map[string]string{},
				DurationBuckets: []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10},
			},
		},
		Tracing: TracingConfig{
			Enabled: false,
			Sampler: SamplerConfig{
				Type:        "always_on",
				Ratio:       1.0,
				ParentBased: true,
			},
		},
		Logging: LoggingConfig{
			Enabled: true,
		},
	}
}
