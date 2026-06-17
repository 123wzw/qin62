package tracing

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	semconv "go.opentelemetry.io/otel/semconv/v1.17.0"
	"go.opentelemetry.io/otel/trace"
)

const (
	TraceIDHeader = "X-Trace-ID"
)

type HTTPMiddleware struct {
	tracer     Tracer
	service    string
	propagator propagation.TextMapPropagator
}

func NewHTTPMiddleware(t Tracer, service string) *HTTPMiddleware {
	m := &HTTPMiddleware{
		tracer:  t,
		service: service,
	}

	if otlTracer, ok := t.(*OTLTracer); ok {
		m.propagator = otlTracer.Propagator()
	}

	return m
}

func (m *HTTPMiddleware) Handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()

		if m.propagator != nil {
			ctx = m.propagator.Extract(ctx, propagation.HeaderCarrier(r.Header))
		}

		ctx = WithContext(ctx, m.tracer)

		opts := []SpanOption{
			WithSpanKind(trace.SpanKindServer),
			WithAttributes(
				semconv.HTTPMethodKey.String(r.Method),
				semconv.HTTPSchemeKey.String(r.URL.Scheme),
				semconv.HTTPURLKey.String(r.URL.String()),
				semconv.NetHostNameKey.String(r.Host),
				attribute.String("http.path", r.URL.Path),
			),
		}

		ctx, span := m.tracer.Start(ctx, r.URL.Path, opts...)
		defer span.End()

		traceID := span.TraceID()
		if traceID != "" {
			w.Header().Set(TraceIDHeader, traceID)
		}

		r = r.WithContext(ctx)

		rw := &responseWriter{
			ResponseWriter: w,
			statusCode:     http.StatusOK,
		}

		next.ServeHTTP(rw, r)

		span.SetAttributes(
			semconv.HTTPStatusCodeKey.Int(rw.statusCode),
		)

		if rw.statusCode >= 400 {
			span.SetStatus(SpanStatusCodeError, "HTTP error: "+strconv.Itoa(rw.statusCode))
		} else {
			span.SetStatus(SpanStatusCodeOK, "")
		}
	})
}

func (m *HTTPMiddleware) RoundTripper(next http.RoundTripper) http.RoundTripper {
	if next == nil {
		next = http.DefaultTransport
	}

	return roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		ctx := r.Context()

		opts := []SpanOption{
			WithSpanKind(trace.SpanKindClient),
			WithAttributes(
				semconv.HTTPMethodKey.String(r.Method),
				semconv.HTTPSchemeKey.String(r.URL.Scheme),
				semconv.HTTPURLKey.String(r.URL.String()),
				semconv.NetHostNameKey.String(r.URL.Host),
				attribute.String("http.path", r.URL.Path),
				attribute.String("service.name", m.service),
			),
		}

		ctx, span := m.tracer.Start(ctx, r.URL.Path, opts...)
		defer span.End()

		if m.propagator != nil {
			m.propagator.Inject(ctx, propagation.HeaderCarrier(r.Header))
		}

		r = r.WithContext(ctx)

		start := time.Now()
		resp, err := next.RoundTrip(r)
		duration := time.Since(start)

		span.SetAttributes(
			attribute.Int64("http.duration_ms", duration.Milliseconds()),
		)

		if err != nil {
			span.RecordError(err)
			span.SetStatus(SpanStatusCodeError, err.Error())
			return resp, err
		}

		if resp != nil {
			span.SetAttributes(
				semconv.HTTPStatusCodeKey.Int(resp.StatusCode),
			)

			if resp.StatusCode >= 400 {
				span.SetStatus(SpanStatusCodeError, "HTTP error: "+strconv.Itoa(resp.StatusCode))
			} else {
				span.SetStatus(SpanStatusCodeOK, "")
			}
		}

		return resp, err
	})
}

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

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func GetTraceID(ctx context.Context) string {
	spanCtx := trace.SpanContextFromContext(ctx)
	if spanCtx.IsValid() {
		return spanCtx.TraceID().String()
	}
	return ""
}

func GetSpanID(ctx context.Context) string {
	spanCtx := trace.SpanContextFromContext(ctx)
	if spanCtx.IsValid() {
		return spanCtx.SpanID().String()
	}
	return ""
}
