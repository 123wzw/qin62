package tracing

import (
	"errors"
	"fmt"

	"go.opentelemetry.io/otel/exporters/jaeger"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

type JaegerConfig struct {
	Endpoint    string
	AgentHost   string
	AgentPort   int
	Username    string
	Password    string
	ServiceName string
}

func NewJaegerExporter(config JaegerConfig) (sdktrace.SpanExporter, error) {
	if config.Endpoint == "" && config.AgentHost == "" {
		return nil, errors.New("either endpoint or agent host must be specified")
	}

	var opts []jaeger.Option

	if config.Endpoint != "" {
		collectorOpts := []jaeger.CollectorEndpointOption{
			jaeger.WithEndpoint(config.Endpoint),
		}
		if config.Username != "" {
			collectorOpts = append(collectorOpts, jaeger.WithUsername(config.Username))
		}
		if config.Password != "" {
			collectorOpts = append(collectorOpts, jaeger.WithPassword(config.Password))
		}
		opts = append(opts, jaeger.WithCollectorEndpoint(collectorOpts...))
	} else {
		agentPort := config.AgentPort
		if agentPort == 0 {
			agentPort = 6831
		}
		opts = append(opts, jaeger.WithAgentHost(config.AgentHost))
		opts = append(opts, jaeger.WithAgentPort(fmt.Sprintf("%d", agentPort)))
	}

	exporter, err := jaeger.New(opts...)
	if err != nil {
		return nil, fmt.Errorf("failed to create Jaeger exporter: %w", err)
	}

	return exporter, nil
}

func NewOTLTracerWithJaeger(serviceName string, jaegerConfig JaegerConfig, tracerConfig Config) (*OTLTracer, error) {
	tracerConfig.ServiceName = serviceName
	if jaegerConfig.ServiceName != "" {
		tracerConfig.ServiceName = jaegerConfig.ServiceName
	}

	exporter, err := NewJaegerExporter(jaegerConfig)
	if err != nil {
		return nil, err
	}

	return NewOTLTracer(tracerConfig, exporter)
}
