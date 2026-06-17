package tracing

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.17.0"
	"go.opentelemetry.io/otel/trace"
)

type OTLTracer struct {
	mu              sync.RWMutex
	config          Config
	tracer          trace.Tracer
	tracerProvider  *sdktrace.TracerProvider
	exporter        sdktrace.SpanExporter
	propagator      propagation.TextMapPropagator
	shutdownOnce    sync.Once
}

type otelSpan struct {
	span trace.Span
}

func NewOTLTracer(config Config, exporter sdktrace.SpanExporter) (*OTLTracer, error) {
	if config.ServiceName == "" {
		return nil, errors.New("service name is required")
	}

	t := &OTLTracer{
		config:   config,
		exporter: exporter,
	}

	if err := t.init(); err != nil {
		return nil, fmt.Errorf("failed to initialize tracer: %w", err)
	}

	return t, nil
}

func (t *OTLTracer) init() error {
	t.mu.Lock()
	defer t.mu.Unlock()

	resourceAttrs := []attribute.KeyValue{
		semconv.ServiceNameKey.String(t.config.ServiceName),
	}

	if t.config.ServiceVersion != "" {
		resourceAttrs = append(resourceAttrs, semconv.ServiceVersionKey.String(t.config.ServiceVersion))
	}

	if t.config.Environment != "" {
		resourceAttrs = append(resourceAttrs, attribute.String("environment", t.config.Environment))
	}

	resourceAttrs = append(resourceAttrs, t.config.ResourceAttrs...)

	res, err := resource.New(
		context.Background(),
		resource.WithAttributes(resourceAttrs...),
		resource.WithFromEnv(),
		resource.WithTelemetrySDK(),
	)
	if err != nil {
		return fmt.Errorf("failed to create resource: %w", err)
	}

	sampler := t.createSampler()

	batchOpts := []sdktrace.BatchSpanProcessorOption{}
	if t.config.Sampler.MaxQueueSize > 0 {
		batchOpts = append(batchOpts, sdktrace.WithMaxQueueSize(t.config.Sampler.MaxQueueSize))
	}
	if t.config.Sampler.MaxExportBatchSize > 0 {
		batchOpts = append(batchOpts, sdktrace.WithMaxExportBatchSize(t.config.Sampler.MaxExportBatchSize))
	}
	if t.config.Sampler.BatchTimeout > 0 {
		batchOpts = append(batchOpts, sdktrace.WithBatchTimeout(t.config.Sampler.BatchTimeout))
	}

	t.tracerProvider = sdktrace.NewTracerProvider(
		sdktrace.WithSampler(sampler),
		sdktrace.WithResource(res),
		sdktrace.WithSpanProcessor(
			sdktrace.NewBatchSpanProcessor(t.exporter, batchOpts...),
		),
	)

	otel.SetTracerProvider(t.tracerProvider)

	t.propagator = propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.B3{},
	)
	otel.SetTextMapPropagator(t.propagator)

	t.tracer = t.tracerProvider.Tracer(
		t.config.ServiceName,
		trace.WithInstrumentationVersion(t.config.ServiceVersion),
	)

	return nil
}

func (t *OTLTracer) createSampler() sdktrace.Sampler {
	var sampler sdktrace.Sampler

	switch t.config.Sampler.Type {
	case "always_on":
		sampler = sdktrace.AlwaysSample()
	case "always_off":
		sampler = sdktrace.NeverSample()
	case "ratio", "traceidratio":
		ratio := t.config.Sampler.Ratio
		if ratio <= 0 {
			ratio = 0.01
		}
		if ratio > 1 {
			ratio = 1
		}
		sampler = sdktrace.TraceIDRatioBased(ratio)
	default:
		sampler = sdktrace.AlwaysSample()
	}

	if t.config.Sampler.ParentBased {
		sampler = sdktrace.ParentBased(sampler)
	}

	return sampler
}

func (t *OTLTracer) Start(ctx context.Context, name string, opts ...SpanOption) (context.Context, Span) {
	t.mu.RLock()
	defer t.mu.RUnlock()

	cfg := &spanConfig{}
	for _, opt := range opts {
		opt.apply(cfg)
	}

	otelOpts := []trace.SpanStartOption{}
	if len(cfg.attributes) > 0 {
		otelOpts = append(otelOpts, trace.WithAttributes(cfg.attributes...))
	}
	if !cfg.startTime.IsZero() {
		otelOpts = append(otelOpts, trace.WithTimestamp(cfg.startTime))
	}
	if cfg.kind != 0 {
		otelOpts = append(otelOpts, trace.WithSpanKind(cfg.kind))
	}
	if len(cfg.links) > 0 {
		otelOpts = append(otelOpts, trace.WithLinks(cfg.links...))
	}

	ctx, span := t.tracer.Start(ctx, name, otelOpts...)
	return ctx, &otelSpan{span: span}
}

func (t *OTLTracer) Shutdown(ctx context.Context) error {
	var err error
	t.shutdownOnce.Do(func() {
		t.mu.Lock()
		defer t.mu.Unlock()

		shutdownCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()

		if t.tracerProvider != nil {
			err = t.tracerProvider.Shutdown(shutdownCtx)
		}
	})
	return err
}

func (t *OTLTracer) Provider() interface{} {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.tracerProvider
}

func (s *otelSpan) End(opts ...SpanEndOption) {
	cfg := &spanEndConfig{}
	for _, opt := range opts {
		opt.apply(cfg)
	}

	otelOpts := []trace.SpanEndOption{}
	if !cfg.endTime.IsZero() {
		otelOpts = append(otelOpts, trace.WithTimestamp(cfg.endTime))
	}

	s.span.End(otelOpts...)
}

func (s *otelSpan) AddEvent(name string, opts ...EventOption) {
	cfg := &eventConfig{}
	for _, opt := range opts {
		opt.apply(cfg)
	}

	eventOpts := []trace.EventOption{}
	if len(cfg.attributes) > 0 {
		eventOpts = append(eventOpts, trace.WithAttributes(cfg.attributes...))
	}
	if !cfg.timestamp.IsZero() {
		eventOpts = append(eventOpts, trace.WithTimestamp(cfg.timestamp))
	}

	s.span.AddEvent(name, eventOpts...)
}

func (s *otelSpan) SetAttributes(attrs ...attribute.KeyValue) {
	s.span.SetAttributes(attrs...)
}

func (s *otelSpan) SetStatus(code SpanStatusCode, description string) {
	var otelCode trace.StatusCode
	switch code {
	case SpanStatusCodeOK:
		otelCode = trace.StatusCodeOk
	case SpanStatusCodeError:
		otelCode = trace.StatusCodeError
	default:
		otelCode = trace.StatusCodeUnset
	}
	s.span.SetStatus(otelCode, description)
}

func (s *otelSpan) RecordError(err error, opts ...EventOption) {
	cfg := &eventConfig{}
	for _, opt := range opts {
		opt.apply(cfg)
	}

	eventOpts := []trace.EventOption{}
	if len(cfg.attributes) > 0 {
		eventOpts = append(eventOpts, trace.WithAttributes(cfg.attributes...))
	}
	if !cfg.timestamp.IsZero() {
		eventOpts = append(eventOpts, trace.WithTimestamp(cfg.timestamp))
	}

	s.span.RecordError(err, eventOpts...)
}

func (s *otelSpan) TraceID() string {
	return s.span.SpanContext().TraceID().String()
}

func (s *otelSpan) SpanID() string {
	return s.span.SpanContext().SpanID().String()
}

func (s *otelSpan) IsRecording() bool {
	return s.span.IsRecording()
}

func (s *otelSpan) TracerProvider() trace.TracerProvider {
	return s.span.TracerProvider()
}

func (t *OTLTracer) Propagator() propagation.TextMapPropagator {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.propagator
}
