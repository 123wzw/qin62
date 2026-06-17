package metrics

import (
	"context"
	"net/http"
	"time"
)

type Metrics interface {
	Register() error
	Unregister()
	Handler() http.Handler

	IncRequestTotal(service, namespace, method, statusCode string, labels ...map[string]string)
	ObserveRequestDuration(duration time.Duration, service, namespace, method string, labels ...map[string]string)
	SetActiveConnections(count int, labels ...map[string]string)
	IncRateLimitRejected(labels ...map[string]string)
	IncCircuitBreakerRejected(labels ...map[string]string)
	IncFaultInjected(labels ...map[string]string)
	SetEndpointHealth(endpoint string, healthy bool, labels ...map[string]string)

	WithLabels(labels map[string]string) Metrics
}

type Counter interface {
	Inc(labels ...map[string]string)
	Add(v float64, labels ...map[string]string)
}

type Gauge interface {
	Set(v float64, labels ...map[string]string)
	Inc(labels ...map[string]string)
	Dec(labels ...map[string]string)
	Add(v float64, labels ...map[string]string)
	Sub(v float64, labels ...map[string]string)
}

type Histogram interface {
	Observe(v float64, labels ...map[string]string)
}

type Summary interface {
	Observe(v float64, labels ...map[string]string)
}

type Config struct {
	Namespace       string
	Subsystem       string
	ConstLabels     map[string]string
	DurationBuckets []float64
}

func DefaultConfig() Config {
	return Config{
		Namespace:       "mesh",
		Subsystem:       "",
		ConstLabels:     map[string]string{},
		DurationBuckets: []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10},
	}
}

type ctxKey struct{}

var metricsCtxKey = ctxKey{}

func WithContext(ctx context.Context, m Metrics) context.Context {
	return context.WithValue(ctx, metricsCtxKey, m)
}

func FromContext(ctx context.Context) (Metrics, bool) {
	m, ok := ctx.Value(metricsCtxKey).(Metrics)
	return m, ok
}

func MustFromContext(ctx context.Context) Metrics {
	m, ok := FromContext(ctx)
	if !ok {
		panic("metrics not found in context")
	}
	return m
}
