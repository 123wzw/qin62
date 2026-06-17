package metrics

import (
	"sync"
	"time"
)

type ProxyMetrics struct {
	mu      sync.RWMutex
	metrics Metrics
}

func NewProxyMetrics(m Metrics) *ProxyMetrics {
	return &ProxyMetrics{
		metrics: m,
	}
}

func (p *ProxyMetrics) IncRequest(service, namespace, method, statusCode string, labels ...map[string]string) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	p.metrics.IncRequestTotal(service, namespace, method, statusCode, labels...)
}

func (p *ProxyMetrics) ObserveDuration(duration time.Duration, service, namespace, method string, labels ...map[string]string) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	p.metrics.ObserveRequestDuration(duration, service, namespace, method, labels...)
}

func (p *ProxyMetrics) SetActiveConnections(count int, labels ...map[string]string) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	p.metrics.SetActiveConnections(count, labels...)
}

func (p *ProxyMetrics) IncActiveConnection(labels ...map[string]string) {
	p.mu.Lock()
	defer p.mu.Unlock()

	current := p.getCurrentConnections(labels...)
	p.metrics.SetActiveConnections(current+1, labels...)
}

func (p *ProxyMetrics) DecActiveConnection(labels ...map[string]string) {
	p.mu.Lock()
	defer p.mu.Unlock()

	current := p.getCurrentConnections(labels...)
	if current > 0 {
		p.metrics.SetActiveConnections(current-1, labels...)
	}
}

func (p *ProxyMetrics) getCurrentConnections(labels ...map[string]string) int {
	return 0
}

func (p *ProxyMetrics) IncRateLimitRejected(labels ...map[string]string) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	p.metrics.IncRateLimitRejected(labels...)
}

func (p *ProxyMetrics) IncCircuitBreakerRejected(labels ...map[string]string) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	p.metrics.IncCircuitBreakerRejected(labels...)
}

func (p *ProxyMetrics) IncFaultInjected(labels ...map[string]string) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	p.metrics.IncFaultInjected(labels...)
}

func (p *ProxyMetrics) SetEndpointHealth(endpoint string, healthy bool, labels ...map[string]string) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	p.metrics.SetEndpointHealth(endpoint, healthy, labels...)
}

func (p *ProxyMetrics) WithLabels(labels map[string]string) *ProxyMetrics {
	p.mu.RLock()
	defer p.mu.RUnlock()

	return &ProxyMetrics{
		metrics: p.metrics.WithLabels(labels),
	}
}

func (p *ProxyMetrics) Metrics() Metrics {
	p.mu.RLock()
	defer p.mu.RUnlock()

	return p.metrics
}
