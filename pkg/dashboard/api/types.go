package api

import (
	"context"
	"time"
)

type ServiceRegistry interface {
	DiscoverAll(ctx context.Context) (map[string][]*ServiceInstance, error)
	Discover(ctx context.Context, serviceName string) ([]*ServiceInstance, error)
}

type ServiceInstance struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	Address   string            `json:"address"`
	Port      int               `json:"port"`
	Protocol  string            `json:"protocol"`
	Version   string            `json:"version"`
	Metadata  map[string]string `json:"metadata"`
	Healthy   bool              `json:"healthy"`
	Weight    int               `json:"weight"`
	Tags      []string          `json:"tags"`
	CreatedAt time.Time         `json:"created_at"`
	UpdatedAt time.Time         `json:"updated_at"`
}

type MetricsProvider interface {
	GetServiceMetrics(ctx context.Context, serviceName string) (*ServiceMetrics, error)
	GetServiceMetricsRange(ctx context.Context, serviceName string, start, end time.Time, step time.Duration) (*MetricsTimeSeries, error)
	GetEdgeMetrics(ctx context.Context, source, target string) (*EdgeMetrics, error)
}

type ServiceMetrics struct {
	QPS        float64 `json:"qps"`
	ErrorRate  float64 `json:"error_rate"`
	P50Latency float64 `json:"p50_latency"`
	P95Latency float64 `json:"p95_latency"`
	P99Latency float64 `json:"p99_latency"`
}

type EdgeMetrics struct {
	QPS       float64 `json:"qps"`
	ErrorRate float64 `json:"error_rate"`
	Latency   float64 `json:"latency"`
}

type MetricsTimeSeries struct {
	Timestamps []time.Time `json:"timestamps"`
	QPS        []float64   `json:"qps"`
	ErrorRate  []float64   `json:"error_rate"`
	LatencyP50 []float64   `json:"latency_p50"`
	LatencyP95 []float64   `json:"latency_p95"`
	LatencyP99 []float64   `json:"latency_p99"`
}

type LogProvider interface {
	GetLogs(ctx context.Context, serviceName string, limit int) ([]*LogEntry, error)
	StreamLogs(ctx context.Context, serviceName string) (<-chan *LogEntry, error)
}

type LogEntry struct {
	Timestamp time.Time `json:"timestamp"`
	Service   string    `json:"service"`
	Level     string    `json:"level"`
	Message   string    `json:"message"`
	TraceID   string    `json:"trace_id,omitempty"`
	Metadata  map[string]string `json:"metadata,omitempty"`
}

type TopologyData struct {
	Nodes []TopologyNode `json:"nodes"`
	Edges []TopologyEdge `json:"edges"`
}

type TopologyNode struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Namespace   string            `json:"namespace,omitempty"`
	InstanceCount int             `json:"instance_count"`
	HealthStatus string           `json:"health_status"`
	Version     string            `json:"version,omitempty"`
	Metadata    map[string]string `json:"metadata,omitempty"`
	Metrics     *ServiceMetrics   `json:"metrics,omitempty"`
	IsRootCause bool              `json:"is_root_cause,omitempty"`
}

type TopologyEdge struct {
	ID         string       `json:"id"`
	Source     string       `json:"source"`
	Target     string       `json:"target"`
	QPS        float64      `json:"qps"`
	ErrorRate  float64      `json:"error_rate"`
	Latency    float64      `json:"latency"`
	Protocol   string       `json:"protocol,omitempty"`
}

type ServiceDetail struct {
	Name          string            `json:"name"`
	Namespace     string            `json:"namespace"`
	InstanceCount int               `json:"instance_count"`
	Instances     []*ServiceInstance `json:"instances"`
	HealthStatus  string            `json:"health_status"`
	Versions      []string          `json:"versions"`
	Upstream      []*DependencyInfo `json:"upstream"`
	Downstream    []*DependencyInfo `json:"downstream"`
	Metrics       *ServiceMetrics   `json:"metrics,omitempty"`
	Metadata      map[string]string `json:"metadata,omitempty"`
}

type DependencyInfo struct {
	ServiceName string          `json:"service_name"`
	Metrics     *EdgeMetrics    `json:"metrics,omitempty"`
}

type RCAResult struct {
	RootCauses   []RootCauseNode `json:"root_causes"`
	Suspects     []SuspectNode   `json:"suspects"`
	AnalysisTime time.Time       `json:"analysis_time"`
	Summary      string          `json:"summary"`
}

type RootCauseNode struct {
	Service    string  `json:"service"`
	Confidence float64 `json:"confidence"`
	Reason     string  `json:"reason"`
	Impact     string  `json:"impact"`
}

type SuspectNode struct {
	Service    string  `json:"service"`
	Confidence float64 `json:"confidence"`
	Reason     string  `json:"reason"`
}
