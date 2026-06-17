package tracing

import (
	"context"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

type Tracer interface {
	Start(ctx context.Context, name string, opts ...SpanOption) (context.Context, Span)
	Shutdown(ctx context.Context) error
	Provider() interface{}
}

type Span interface {
	End(opts ...SpanEndOption)
	AddEvent(name string, opts ...EventOption)
	SetAttributes(attrs ...attribute.KeyValue)
	SetStatus(code SpanStatusCode, description string)
	RecordError(err error, opts ...EventOption)
	TraceID() string
	SpanID() string
	IsRecording() bool
	TracerProvider() trace.TracerProvider
}

type SpanOption interface {
	apply(*spanConfig)
}

type SpanEndOption interface {
	apply(*spanEndConfig)
}

type EventOption interface {
	apply(*eventConfig)
}

type SpanStatusCode int

const (
	SpanStatusCodeUnset SpanStatusCode = iota
	SpanStatusCodeError
	SpanStatusCodeOK
)

type Config struct {
	ServiceName    string
	ServiceVersion string
	Environment    string
	Sampler        SamplerConfig
	ResourceAttrs  []attribute.KeyValue
}

type SamplerConfig struct {
	Type              string
	Ratio             float64
	ParentBased       bool
	MaxQueueSize      int
	MaxExportBatchSize int
	BatchTimeout      time.Duration
}

type spanConfig struct {
	attributes []attribute.KeyValue
	startTime  time.Time
	kind       trace.SpanKind
	links      []trace.Link
}

type spanEndConfig struct {
	endTime time.Time
}

type eventConfig struct {
	attributes []attribute.KeyValue
	timestamp  time.Time
}

func WithAttributes(attrs ...attribute.KeyValue) SpanOption {
	return spanOptionFunc(func(c *spanConfig) {
		c.attributes = append(c.attributes, attrs...)
	})
}

func WithStartTime(t time.Time) SpanOption {
	return spanOptionFunc(func(c *spanConfig) {
		c.startTime = t
	})
}

func WithSpanKind(kind trace.SpanKind) SpanOption {
	return spanOptionFunc(func(c *spanConfig) {
		c.kind = kind
	})
}

func WithLinks(links ...trace.Link) SpanOption {
	return spanOptionFunc(func(c *spanConfig) {
		c.links = append(c.links, links...)
	})
}

func WithEndTime(t time.Time) SpanEndOption {
	return spanEndOptionFunc(func(c *spanEndConfig) {
		c.endTime = t
	})
}

func WithEventAttributes(attrs ...attribute.KeyValue) EventOption {
	return eventOptionFunc(func(c *eventConfig) {
		c.attributes = append(c.attributes, attrs...)
	})
}

func WithEventTimestamp(t time.Time) EventOption {
	return eventOptionFunc(func(c *eventConfig) {
		c.timestamp = t
	})
}

type spanOptionFunc func(*spanConfig)

func (f spanOptionFunc) apply(c *spanConfig) {
	f(c)
}

type spanEndOptionFunc func(*spanEndConfig)

func (f spanEndOptionFunc) apply(c *spanEndConfig) {
	f(c)
}

type eventOptionFunc func(*eventConfig)

func (f eventOptionFunc) apply(c *eventConfig) {
	f(c)
}

type ctxKey struct{}

var tracerCtxKey = ctxKey{}

func WithContext(ctx context.Context, t Tracer) context.Context {
	return context.WithValue(ctx, tracerCtxKey, t)
}

func FromContext(ctx context.Context) (Tracer, bool) {
	t, ok := ctx.Value(tracerCtxKey).(Tracer)
	return t, ok
}

func MustFromContext(ctx context.Context) Tracer {
	t, ok := FromContext(ctx)
	if !ok {
		panic("tracer not found in context")
	}
	return t
}

func StartSpan(ctx context.Context, name string, opts ...SpanOption) (context.Context, Span) {
	if t, ok := FromContext(ctx); ok {
		return t.Start(ctx, name, opts...)
	}
	return ctx, &noopSpan{}
}

type noopSpan struct{}

func (n *noopSpan) End(opts ...SpanEndOption)                           {}
func (n *noopSpan) AddEvent(name string, opts ...EventOption)           {}
func (n *noopSpan) SetAttributes(attrs ...attribute.KeyValue)           {}
func (n *noopSpan) SetStatus(code SpanStatusCode, description string)   {}
func (n *noopSpan) RecordError(err error, opts ...EventOption)          {}
func (n *noopSpan) TraceID() string                                     { return "" }
func (n *noopSpan) SpanID() string                                      { return "" }
func (n *noopSpan) IsRecording() bool                                   { return false }
func (n *noopSpan) TracerProvider() trace.TracerProvider                { return nil }
