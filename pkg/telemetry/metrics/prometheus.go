package metrics

import (
	"net/http"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type PrometheusMetrics struct {
	mu        sync.RWMutex
	config    Config
	registry  *prometheus.Registry
	labels    map[string]string

	requestTotal          *prometheus.CounterVec
	requestDuration       *prometheus.HistogramVec
	activeConnections     *prometheus.GaugeVec
	rateLimitRejected     *prometheus.CounterVec
	circuitBreakerRejected *prometheus.CounterVec
	faultInjected         *prometheus.CounterVec
	endpointHealthStatus  *prometheus.GaugeVec
}

func NewPrometheusMetrics(config Config) *PrometheusMetrics {
	if config.Namespace == "" {
		config.Namespace = "mesh"
	}
	if len(config.DurationBuckets) == 0 {
		config.DurationBuckets = DefaultConfig().DurationBuckets
	}

	return &PrometheusMetrics{
		config:   config,
		registry: prometheus.NewRegistry(),
		labels:   make(map[string]string),
	}
}

func (p *PrometheusMetrics) Register() error {
	p.mu.Lock()
	defer p.mu.Unlock()

	labelNames := []string{"service", "namespace", "method", "status_code"}
	for k := range p.labels {
		labelNames = append(labelNames, k)
	}

	p.requestTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace:   p.config.Namespace,
			Subsystem:   p.config.Subsystem,
			Name:        "request_total",
			Help:        "Total number of requests",
			ConstLabels: p.config.ConstLabels,
		},
		labelNames,
	)

	p.requestDuration = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Namespace:   p.config.Namespace,
			Subsystem:   p.config.Subsystem,
			Name:        "request_duration_seconds",
			Help:        "Request duration in seconds",
			Buckets:     p.config.DurationBuckets,
			ConstLabels: p.config.ConstLabels,
		},
		[]string{"service", "namespace", "method"},
	)

	p.activeConnections = prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Namespace:   p.config.Namespace,
			Subsystem:   p.config.Subsystem,
			Name:        "active_connections",
			Help:        "Current number of active connections",
			ConstLabels: p.config.ConstLabels,
		},
		[]string{},
	)

	p.rateLimitRejected = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace:   p.config.Namespace,
			Subsystem:   p.config.Subsystem,
			Name:        "ratelimit_rejected_total",
			Help:        "Total number of rate limit rejected requests",
			ConstLabels: p.config.ConstLabels,
		},
		[]string{},
	)

	p.circuitBreakerRejected = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace:   p.config.Namespace,
			Subsystem:   p.config.Subsystem,
			Name:        "circuitbreaker_rejected_total",
			Help:        "Total number of circuit breaker rejected requests",
			ConstLabels: p.config.ConstLabels,
		},
		[]string{},
	)

	p.faultInjected = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace:   p.config.Namespace,
			Subsystem:   p.config.Subsystem,
			Name:        "fault_injected_total",
			Help:        "Total number of fault injected requests",
			ConstLabels: p.config.ConstLabels,
		},
		[]string{},
	)

	p.endpointHealthStatus = prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Namespace:   p.config.Namespace,
			Subsystem:   p.config.Subsystem,
			Name:        "endpoint_health_status",
			Help:        "Endpoint health status (1 for healthy, 0 for unhealthy)",
			ConstLabels: p.config.ConstLabels,
		},
		[]string{"endpoint"},
	)

	p.registry.MustRegister(
		p.requestTotal,
		p.requestDuration,
		p.activeConnections,
		p.rateLimitRejected,
		p.circuitBreakerRejected,
		p.faultInjected,
		p.endpointHealthStatus,
	)

	return nil
}

func (p *PrometheusMetrics) Unregister() {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.registry.Unregister(p.requestTotal)
	p.registry.Unregister(p.requestDuration)
	p.registry.Unregister(p.activeConnections)
	p.registry.Unregister(p.rateLimitRejected)
	p.registry.Unregister(p.circuitBreakerRejected)
	p.registry.Unregister(p.faultInjected)
	p.registry.Unregister(p.endpointHealthStatus)
}

func (p *PrometheusMetrics) Handler() http.Handler {
	return promhttp.HandlerFor(p.registry, promhttp.HandlerOpts{})
}

func (p *PrometheusMetrics) mergeLabels(base map[string]string, extra ...map[string]string) prometheus.Labels {
	result := make(prometheus.Labels)
	for k, v := range base {
		result[k] = v
	}
	for _, labels := range extra {
		for k, v := range labels {
			result[k] = v
		}
	}
	return result
}

func (p *PrometheusMetrics) IncRequestTotal(service, namespace, method, statusCode string, labels ...map[string]string) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	base := map[string]string{
		"service":     service,
		"namespace":   namespace,
		"method":      method,
		"status_code": statusCode,
	}
	merged := p.mergeLabels(base, labels...)
	p.requestTotal.With(merged).Inc()
}

func (p *PrometheusMetrics) ObserveRequestDuration(duration time.Duration, service, namespace, method string, labels ...map[string]string) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	base := map[string]string{
		"service":   service,
		"namespace": namespace,
		"method":    method,
	}
	merged := p.mergeLabels(base, labels...)
	p.requestDuration.With(merged).Observe(duration.Seconds())
}

func (p *PrometheusMetrics) SetActiveConnections(count int, labels ...map[string]string) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	merged := p.mergeLabels(map[string]string{}, labels...)
	p.activeConnections.With(merged).Set(float64(count))
}

func (p *PrometheusMetrics) IncRateLimitRejected(labels ...map[string]string) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	merged := p.mergeLabels(map[string]string{}, labels...)
	p.rateLimitRejected.With(merged).Inc()
}

func (p *PrometheusMetrics) IncCircuitBreakerRejected(labels ...map[string]string) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	merged := p.mergeLabels(map[string]string{}, labels...)
	p.circuitBreakerRejected.With(merged).Inc()
}

func (p *PrometheusMetrics) IncFaultInjected(labels ...map[string]string) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	merged := p.mergeLabels(map[string]string{}, labels...)
	p.faultInjected.With(merged).Inc()
}

func (p *PrometheusMetrics) SetEndpointHealth(endpoint string, healthy bool, labels ...map[string]string) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	base := map[string]string{"endpoint": endpoint}
	merged := p.mergeLabels(base, labels...)
	value := 0.0
	if healthy {
		value = 1.0
	}
	p.endpointHealthStatus.With(merged).Set(value)
}

func (p *PrometheusMetrics) WithLabels(labels map[string]string) Metrics {
	p.mu.RLock()
	defer p.mu.RUnlock()

	newLabels := make(map[string]string)
	for k, v := range p.labels {
		newLabels[k] = v
	}
	for k, v := range labels {
		newLabels[k] = v
	}

	pm := &PrometheusMetrics{
		config:   p.config,
		registry: p.registry,
		labels:   newLabels,
	}

	pm.requestTotal = p.requestTotal
	pm.requestDuration = p.requestDuration
	pm.activeConnections = p.activeConnections
	pm.rateLimitRejected = p.rateLimitRejected
	pm.circuitBreakerRejected = p.circuitBreakerRejected
	pm.faultInjected = p.faultInjected
	pm.endpointHealthStatus = p.endpointHealthStatus

	return pm
}
