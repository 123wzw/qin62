package metrics

import (
	"net/http"
	"strconv"
	"time"
)

type responseWriter struct {
	http.ResponseWriter
	statusCode int
}

func (rw *responseWriter) WriteHeader(code int) {
	rw.statusCode = code
	rw.ResponseWriter.WriteHeader(code)
}

func (rw *responseWriter) Write(b []byte) (int, error) {
	if rw.statusCode == 0 {
		rw.statusCode = http.StatusOK
	}
	return rw.ResponseWriter.Write(b)
}

type HTTPMiddleware struct {
	metrics   Metrics
	service   string
	namespace string
}

func NewHTTPMiddleware(m Metrics, service, namespace string) *HTTPMiddleware {
	return &HTTPMiddleware{
		metrics:   m,
		service:   service,
		namespace: namespace,
	}
}

func (m *HTTPMiddleware) Handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()

		rw := &responseWriter{
			ResponseWriter: w,
			statusCode:     http.StatusOK,
		}

		ctx := WithContext(r.Context(), m.metrics)
		r = r.WithContext(ctx)

		next.ServeHTTP(rw, r)

		duration := time.Since(start)
		statusCode := strconv.Itoa(rw.statusCode)

		m.metrics.IncRequestTotal(
			m.service,
			m.namespace,
			r.Method,
			statusCode,
		)
		m.metrics.ObserveRequestDuration(
			duration,
			m.service,
			m.namespace,
			r.Method,
		)
	})
}

func (m *HTTPMiddleware) RoundTripper(next http.RoundTripper) http.RoundTripper {
	if next == nil {
		next = http.DefaultTransport
	}

	return roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		start := time.Now()

		resp, err := next.RoundTrip(r)

		duration := time.Since(start)
		statusCode := "0"
		if resp != nil {
			statusCode = strconv.Itoa(resp.StatusCode)
		}

		m.metrics.IncRequestTotal(
			m.service,
			m.namespace,
			r.Method,
			statusCode,
		)
		m.metrics.ObserveRequestDuration(
			duration,
			m.service,
			m.namespace,
			r.Method,
		)

		return resp, err
	})
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func MetricsHandler(m Metrics) http.Handler {
	return m.Handler()
}
