package tracing

import (
	"context"
	"net/http"

	"go.opentelemetry.io/otel/propagation"
)

type PropagatorType string

const (
	PropagatorW3C PropagatorType = "w3c"
	PropagatorB3  PropagatorType = "b3"
	PropagatorAll PropagatorType = "all"
)

type Propagation struct {
	propagator propagation.TextMapPropagator
}

func NewPropagation(types ...PropagatorType) *Propagation {
	var propagators []propagation.TextMapPropagator

	if len(types) == 0 {
		types = []PropagatorType{PropagatorAll}
	}

	for _, t := range types {
		switch t {
		case PropagatorW3C:
			propagators = append(propagators, propagation.TraceContext{})
		case PropagatorB3:
			propagators = append(propagators, propagation.B3{})
		case PropagatorAll:
			propagators = append(propagators, propagation.TraceContext{}, propagation.B3{})
		}
	}

	return &Propagation{
		propagator: propagation.NewCompositeTextMapPropagator(propagators...),
	}
}

func (p *Propagation) Inject(ctx context.Context, carrier propagation.TextMapCarrier) {
	p.propagator.Inject(ctx, carrier)
}

func (p *Propagation) Extract(ctx context.Context, carrier propagation.TextMapCarrier) context.Context {
	return p.propagator.Extract(ctx, carrier)
}

func (p *Propagation) InjectHTTPHeaders(ctx context.Context, header http.Header) {
	p.Inject(ctx, propagation.HeaderCarrier(header))
}

func (p *Propagation) ExtractHTTPHeaders(ctx context.Context, header http.Header) context.Context {
	return p.Extract(ctx, propagation.HeaderCarrier(header))
}

func (p *Propagation) Fields() []string {
	return p.propagator.Fields()
}

func InjectTraceContext(ctx context.Context, header http.Header) {
	propagation.TraceContext{}.Inject(ctx, propagation.HeaderCarrier(header))
	propagation.B3{}.Inject(ctx, propagation.HeaderCarrier(header))
}

func ExtractTraceContext(ctx context.Context, header http.Header) context.Context {
	ctx = propagation.TraceContext{}.Extract(ctx, propagation.HeaderCarrier(header))
	ctx = propagation.B3{}.Extract(ctx, propagation.HeaderCarrier(header))
	return ctx
}

type MetadataCarrier map[string]string

func (m MetadataCarrier) Get(key string) string {
	return m[key]
}

func (m MetadataCarrier) Set(key string, value string) {
	m[key] = value
}

func (m MetadataCarrier) Keys() []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

func InjectMetadata(ctx context.Context, metadata map[string]string) {
	carrier := MetadataCarrier(metadata)
	propagation.TraceContext{}.Inject(ctx, carrier)
	propagation.B3{}.Inject(ctx, carrier)
}

func ExtractMetadata(ctx context.Context, metadata map[string]string) context.Context {
	carrier := MetadataCarrier(metadata)
	ctx = propagation.TraceContext{}.Extract(ctx, carrier)
	ctx = propagation.B3{}.Extract(ctx, carrier)
	return ctx
}
