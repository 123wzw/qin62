package metrics

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/assert"
)

func TestNewPrometheusMetrics(t *testing.T) {
	t.Run("create with default config", func(t *testing.T) {
		pm := NewPrometheusMetrics(Config{})
		assert.NotNil(t, pm)
		assert.NotNil(t, pm.registry)
	})

	t.Run("create with custom config", func(t *testing.T) {
		config := Config{
			Namespace:   "test",
			Subsystem:   "proxy",
			ConstLabels: map[string]string{"env": "test"},
			DurationBuckets: []float64{0.1, 0.5, 1, 5},
		}

		pm := NewPrometheusMetrics(config)
		assert.NotNil(t, pm)
	})
}

func TestPrometheusMetrics_Register(t *testing.T) {
	t.Run("register metrics", func(t *testing.T) {
		pm := NewPrometheusMetrics(Config{Namespace: "test_register"})
		err := pm.Register()
		assert.NoError(t, err)

		assert.NotNil(t, pm.requestTotal)
		assert.NotNil(t, pm.requestDuration)
		assert.NotNil(t, pm.activeConnections)
		assert.NotNil(t, pm.rateLimitRejected)
		assert.NotNil(t, pm.circuitBreakerRejected)
		assert.NotNil(t, pm.faultInjected)
		assert.NotNil(t, pm.endpointHealthStatus)
	})

	t.Run("register twice", func(t *testing.T) {
		pm := NewPrometheusMetrics(Config{Namespace: "test_register_twice"})
		err := pm.Register()
		assert.NoError(t, err)

		err = pm.Register()
		assert.NoError(t, err)
	})
}

func TestPrometheusMetrics_Unregister(t *testing.T) {
	t.Run("unregister metrics", func(t *testing.T) {
		pm := NewPrometheusMetrics(Config{Namespace: "test_unregister"})
		err := pm.Register()
		assert.NoError(t, err)

		pm.Unregister()
	})
}

func TestPrometheusMetrics_IncRequestTotal(t *testing.T) {
	t.Run("increment request total", func(t *testing.T) {
		pm := NewPrometheusMetrics(Config{Namespace: "test_request_total"})
		err := pm.Register()
		assert.NoError(t, err)

		pm.IncRequestTotal("my-service", "default", "GET", "200")

		metric := &dto.Metric{}
		err = pm.requestTotal.WithLabelValues("my-service", "default", "GET", "200").Write(metric)
		assert.NoError(t, err)
		assert.Equal(t, float64(1), metric.GetCounter().GetValue())
	})

	t.Run("increment with extra labels", func(t *testing.T) {
		pm := NewPrometheusMetrics(Config{Namespace: "test_request_total_labels"})
		err := pm.Register()
		assert.NoError(t, err)

		extraLabels := map[string]string{"route": "/api/v1/users"}
		pm.IncRequestTotal("my-service", "default", "POST", "201", extraLabels)

		metric := &dto.Metric{}
		err = pm.requestTotal.WithLabelValues("my-service", "default", "POST", "201", "/api/v1/users").Write(metric)
		assert.NoError(t, err)
		assert.Equal(t, float64(1), metric.GetCounter().GetValue())
	})
}

func TestPrometheusMetrics_ObserveRequestDuration(t *testing.T) {
	t.Run("observe request duration", func(t *testing.T) {
		pm := NewPrometheusMetrics(Config{Namespace: "test_duration"})
		err := pm.Register()
		assert.NoError(t, err)

		pm.ObserveRequestDuration(150*time.Millisecond, "my-service", "default", "GET")

		metric := &dto.Metric{}
		err = pm.requestDuration.WithLabelValues("my-service", "default", "GET").Write(metric)
		assert.NoError(t, err)
		assert.Equal(t, uint64(1), metric.GetHistogram().GetSampleCount())
		assert.InDelta(t, 0.15, metric.GetHistogram().GetSampleSum(), 0.001)
	})

	t.Run("observe multiple durations", func(t *testing.T) {
		pm := NewPrometheusMetrics(Config{Namespace: "test_duration_multi"})
		err := pm.Register()
		assert.NoError(t, err)

		durations := []time.Duration{
			50 * time.Millisecond,
			100 * time.Millisecond,
			200 * time.Millisecond,
			500 * time.Millisecond,
		}

		for _, d := range durations {
			pm.ObserveRequestDuration(d, "my-service", "default", "GET")
		}

		metric := &dto.Metric{}
		err = pm.requestDuration.WithLabelValues("my-service", "default", "GET").Write(metric)
		assert.NoError(t, err)
		assert.Equal(t, uint64(4), metric.GetHistogram().GetSampleCount())
		assert.InDelta(t, 0.85, metric.GetHistogram().GetSampleSum(), 0.001)
	})
}

func TestPrometheusMetrics_SetActiveConnections(t *testing.T) {
	t.Run("set active connections", func(t *testing.T) {
		pm := NewPrometheusMetrics(Config{Namespace: "test_active_conns"})
		err := pm.Register()
		assert.NoError(t, err)

		pm.SetActiveConnections(42)

		metric := &dto.Metric{}
		err = pm.activeConnections.WithLabelValues().Write(metric)
		assert.NoError(t, err)
		assert.Equal(t, float64(42), metric.GetGauge().GetValue())
	})

	t.Run("update active connections", func(t *testing.T) {
		pm := NewPrometheusMetrics(Config{Namespace: "test_active_conns_update"})
		err := pm.Register()
		assert.NoError(t, err)

		pm.SetActiveConnections(10)
		pm.SetActiveConnections(25)

		metric := &dto.Metric{}
		err = pm.activeConnections.WithLabelValues().Write(metric)
		assert.NoError(t, err)
		assert.Equal(t, float64(25), metric.GetGauge().GetValue())
	})
}

func TestPrometheusMetrics_IncRateLimitRejected(t *testing.T) {
	t.Run("increment rate limit rejected", func(t *testing.T) {
		pm := NewPrometheusMetrics(Config{Namespace: "test_ratelimit"})
		err := pm.Register()
		assert.NoError(t, err)

		pm.IncRateLimitRejected()

		metric := &dto.Metric{}
		err = pm.rateLimitRejected.WithLabelValues().Write(metric)
		assert.NoError(t, err)
		assert.Equal(t, float64(1), metric.GetCounter().GetValue())
	})

	t.Run("increment multiple times", func(t *testing.T) {
		pm := NewPrometheusMetrics(Config{Namespace: "test_ratelimit_multi"})
		err := pm.Register()
		assert.NoError(t, err)

		for i := 0; i < 10; i++ {
			pm.IncRateLimitRejected()
		}

		metric := &dto.Metric{}
		err = pm.rateLimitRejected.WithLabelValues().Write(metric)
		assert.NoError(t, err)
		assert.Equal(t, float64(10), metric.GetCounter().GetValue())
	})
}

func TestPrometheusMetrics_IncCircuitBreakerRejected(t *testing.T) {
	t.Run("increment circuit breaker rejected", func(t *testing.T) {
		pm := NewPrometheusMetrics(Config{Namespace: "test_circuit_breaker"})
		err := pm.Register()
		assert.NoError(t, err)

		pm.IncCircuitBreakerRejected()

		metric := &dto.Metric{}
		err = pm.circuitBreakerRejected.WithLabelValues().Write(metric)
		assert.NoError(t, err)
		assert.Equal(t, float64(1), metric.GetCounter().GetValue())
	})
}

func TestPrometheusMetrics_IncFaultInjected(t *testing.T) {
	t.Run("increment fault injected", func(t *testing.T) {
		pm := NewPrometheusMetrics(Config{Namespace: "test_fault"})
		err := pm.Register()
		assert.NoError(t, err)

		pm.IncFaultInjected()

		metric := &dto.Metric{}
		err = pm.faultInjected.WithLabelValues().Write(metric)
		assert.NoError(t, err)
		assert.Equal(t, float64(1), metric.GetCounter().GetValue())
	})
}

func TestPrometheusMetrics_SetEndpointHealth(t *testing.T) {
	t.Run("set endpoint healthy", func(t *testing.T) {
		pm := NewPrometheusMetrics(Config{Namespace: "test_health"})
		err := pm.Register()
		assert.NoError(t, err)

		pm.SetEndpointHealth("127.0.0.1:8080", true)

		metric := &dto.Metric{}
		err = pm.endpointHealthStatus.WithLabelValues("127.0.0.1:8080").Write(metric)
		assert.NoError(t, err)
		assert.Equal(t, float64(1), metric.GetGauge().GetValue())
	})

	t.Run("set endpoint unhealthy", func(t *testing.T) {
		pm := NewPrometheusMetrics(Config{Namespace: "test_health_unhealthy"})
		err := pm.Register()
		assert.NoError(t, err)

		pm.SetEndpointHealth("127.0.0.1:8080", false)

		metric := &dto.Metric{}
		err = pm.endpointHealthStatus.WithLabelValues("127.0.0.1:8080").Write(metric)
		assert.NoError(t, err)
		assert.Equal(t, float64(0), metric.GetGauge().GetValue())
	})

	t.Run("update endpoint health status", func(t *testing.T) {
		pm := NewPrometheusMetrics(Config{Namespace: "test_health_update"})
		err := pm.Register()
		assert.NoError(t, err)

		pm.SetEndpointHealth("127.0.0.1:8080", true)
		pm.SetEndpointHealth("127.0.0.1:8080", false)

		metric := &dto.Metric{}
		err = pm.endpointHealthStatus.WithLabelValues("127.0.0.1:8080").Write(metric)
		assert.NoError(t, err)
		assert.Equal(t, float64(0), metric.GetGauge().GetValue())
	})
}

func TestPrometheusMetrics_Handler(t *testing.T) {
	t.Run("metrics handler returns metrics", func(t *testing.T) {
		pm := NewPrometheusMetrics(Config{Namespace: "test_handler"})
		err := pm.Register()
		assert.NoError(t, err)

		pm.IncRequestTotal("test-svc", "default", "GET", "200")
		pm.SetActiveConnections(10)

		req := httptest.NewRequest("GET", "/metrics", nil)
		w := httptest.NewRecorder()
		pm.Handler().ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		body := w.Body.String()
		assert.Contains(t, body, "test_handler_request_total")
		assert.Contains(t, body, "test_handler_active_connections")
	})

	t.Run("metrics content type", func(t *testing.T) {
		pm := NewPrometheusMetrics(Config{Namespace: "test_content_type"})
		err := pm.Register()
		assert.NoError(t, err)

		req := httptest.NewRequest("GET", "/metrics", nil)
		w := httptest.NewRecorder()
		pm.Handler().ServeHTTP(w, req)

		contentType := w.Header().Get("Content-Type")
		assert.Contains(t, contentType, "text/plain")
	})
}

func TestPrometheusMetrics_WithLabels(t *testing.T) {
	t.Run("create metrics with additional labels", func(t *testing.T) {
		pm := NewPrometheusMetrics(Config{Namespace: "test_with_labels"})
		err := pm.Register()
		assert.NoError(t, err)

		labeled := pm.WithLabels(map[string]string{
			"region": "us-east-1",
			"zone":   "a",
		})

		assert.NotNil(t, labeled)
	})
}

func TestPrometheusMetrics_FullWorkflow(t *testing.T) {
	t.Run("complete metrics workflow", func(t *testing.T) {
		pm := NewPrometheusMetrics(Config{
			Namespace: "test_full",
			Subsystem: "proxy",
		})
		err := pm.Register()
		assert.NoError(t, err)

		start := time.Now()

		pm.IncRequestTotal("api-gateway", "default", "GET", "200")
		pm.IncRequestTotal("api-gateway", "default", "POST", "201")
		pm.IncRequestTotal("api-gateway", "default", "GET", "404")

		pm.ObserveRequestDuration(time.Since(start), "api-gateway", "default", "GET")

		pm.SetActiveConnections(15)
		pm.IncRateLimitRejected()
		pm.IncCircuitBreakerRejected()
		pm.IncFaultInjected()
		pm.SetEndpointHealth("backend:8080", true)
		pm.SetEndpointHealth("backend:8081", false)

		req := httptest.NewRequest("GET", "/metrics", nil)
		w := httptest.NewRecorder()
		pm.Handler().ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		body := w.Body.String()

		assert.True(t, strings.Contains(body, "test_full_proxy_request_total"))
		assert.True(t, strings.Contains(body, "test_full_proxy_request_duration_seconds"))
		assert.True(t, strings.Contains(body, "test_full_proxy_active_connections"))
		assert.True(t, strings.Contains(body, "test_full_proxy_ratelimit_rejected_total"))
		assert.True(t, strings.Contains(body, "test_full_proxy_circuitbreaker_rejected_total"))
		assert.True(t, strings.Contains(body, "test_full_proxy_fault_injected_total"))
		assert.True(t, strings.Contains(body, "test_full_proxy_endpoint_health_status"))

		assert.True(t, strings.Contains(body, `status_code="200"`))
		assert.True(t, strings.Contains(body, `status_code="201"`))
		assert.True(t, strings.Contains(body, `status_code="404"`))
		assert.True(t, strings.Contains(body, `endpoint="backend:8080"`))
		assert.True(t, strings.Contains(body, `endpoint="backend:8081"`))
	})
}

func TestDefaultConfig(t *testing.T) {
	t.Run("default config has expected values", func(t *testing.T) {
		cfg := DefaultConfig()

		assert.Equal(t, "mesh", cfg.Namespace)
		assert.Equal(t, "", cfg.Subsystem)
		assert.NotEmpty(t, cfg.DurationBuckets)
		assert.Contains(t, cfg.DurationBuckets, 0.005)
		assert.Contains(t, cfg.DurationBuckets, 0.01)
		assert.Contains(t, cfg.DurationBuckets, 0.1)
		assert.Contains(t, cfg.DurationBuckets, 1.0)
		assert.Contains(t, cfg.DurationBuckets, 10.0)
	})
}

func TestConfig_EmptyNamespace(t *testing.T) {
	t.Run("empty namespace defaults to mesh", func(t *testing.T) {
		pm := NewPrometheusMetrics(Config{})
		err := pm.Register()
		assert.NoError(t, err)

		req := httptest.NewRequest("GET", "/metrics", nil)
		w := httptest.NewRecorder()
		pm.Handler().ServeHTTP(w, req)

		body := w.Body.String()
		assert.Contains(t, body, "mesh_request_total")
	})
}
