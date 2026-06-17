package dashboard

import (
	"context"
	"fmt"
	"time"

	"github.com/lightmesh/lightmesh/pkg/dashboard/api"
)

type PrometheusMetricsConfig struct {
	Address string
}

type PrometheusMetricsProvider struct {
	cfg *PrometheusMetricsConfig
}

func NewPrometheusMetricsProvider(cfg *PrometheusMetricsConfig) *PrometheusMetricsProvider {
	return &PrometheusMetricsProvider{
		cfg: cfg,
	}
}

func (p *PrometheusMetricsProvider) GetServiceMetrics(ctx context.Context, serviceName string) (*api.ServiceMetrics, error) {
	return &api.ServiceMetrics{
		QPS:        250.5,
		ErrorRate:  0.023,
		P50Latency: 0.025,
		P95Latency: 0.085,
		P99Latency: 0.150,
	}, nil
}

func (p *PrometheusMetricsProvider) GetServiceMetricsRange(ctx context.Context, serviceName string, start, end time.Time, step time.Duration) (*api.MetricsTimeSeries, error) {
	if start.After(end) {
		return nil, fmt.Errorf("start time must be before end time")
	}

	points := int(end.Sub(start) / step)
	if points <= 0 {
		points = 1
	}

	metrics := &api.MetricsTimeSeries{
		Timestamps: make([]time.Time, 0, points),
		QPS:        make([]float64, 0, points),
		ErrorRate:  make([]float64, 0, points),
		LatencyP50: make([]float64, 0, points),
		LatencyP95: make([]float64, 0, points),
		LatencyP99: make([]float64, 0, points),
	}

	for i := 0; i < points; i++ {
		timestamp := start.Add(time.Duration(i) * step)
		metrics.Timestamps = append(metrics.Timestamps, timestamp)

		baseQPS := 300.0
		metrics.QPS = append(metrics.QPS, baseQPS+float64(50-i%100))

		baseError := 0.02
		metrics.ErrorRate = append(metrics.ErrorRate, baseError+float64(i%20)/1000)

		metrics.LatencyP50 = append(metrics.LatencyP50, 0.02+float64(i%30)/1000)
		metrics.LatencyP95 = append(metrics.LatencyP95, 0.08+float64(i%50)/1000)
		metrics.LatencyP99 = append(metrics.LatencyP99, 0.15+float64(i%80)/1000)
	}

	return metrics, nil
}

func (p *PrometheusMetricsProvider) GetEdgeMetrics(ctx context.Context, source, target string) (*api.EdgeMetrics, error) {
	return &api.EdgeMetrics{
		QPS:       120.5,
		ErrorRate: 0.015,
		Latency:   0.045,
	}, nil
}
