package topology

import (
	"context"
	"sync"
	"time"

	"github.com/sirupsen/logrus"
)

type ServiceDiscovery interface {
	ListServices(ctx context.Context) ([]*ServiceInfo, error)
	WatchServices(ctx context.Context) (<-chan ServiceEvent, error)
}

type ServiceInfo struct {
	Name      string
	Namespace string
	Type      NodeType
	Metadata  map[string]string
}

type ServiceEventType string

const (
	ServiceEventAdded   ServiceEventType = "added"
	ServiceEventRemoved ServiceEventType = "removed"
	ServiceEventUpdated ServiceEventType = "updated"
)

type ServiceEvent struct {
	Type    ServiceEventType
	Service ServiceInfo
}

type MetricsProvider interface {
	GetServiceMetrics(ctx context.Context, namespace, service string) (*ServiceMetrics, error)
	GetEdgeMetrics(ctx context.Context, sourceNS, source, targetNS, target string) (*EdgeMetrics, error)
	ListServiceCallRelations(ctx context.Context) ([]*CallRelation, error)
}

type ServiceMetrics struct {
	QPS        float64
	LatencyP50 float64
	LatencyP99 float64
	ErrorRate  float64
	CallCount  uint64
	ErrorCount uint64
}

type EdgeMetrics struct {
	QPS        float64
	LatencyP50 float64
	LatencyP99 float64
	ErrorRate  float64
	CallCount  uint64
	ErrorCount uint64
}

type CallRelation struct {
	Source          string
	SourceNamespace string
	Target          string
	TargetNamespace string
}

type TraceProvider interface {
	GetServiceDependencies(ctx context.Context, namespace, service string, lookback time.Duration) ([]*TraceDependency, error)
}

type TraceDependency struct {
	ParentService   string
	ParentNamespace string
	ChildService    string
	ChildNamespace  string
	CallCount       uint64
	ErrorCount      uint64
	AvgLatency      float64
	P99Latency      float64
}

type TopologyBuilder struct {
	mu              sync.RWMutex
	graph           *TopologyGraph
	serviceDiscovery ServiceDiscovery
	metricsProvider  MetricsProvider
	traceProvider    TraceProvider
	logger           *logrus.Logger

	updateInterval   time.Duration
	ctx              context.Context
	cancel           context.CancelFunc
	wg               sync.WaitGroup
}

type BuilderOption func(*TopologyBuilder)

func WithUpdateInterval(interval time.Duration) BuilderOption {
	return func(b *TopologyBuilder) {
		b.updateInterval = interval
	}
}

func WithLogger(logger *logrus.Logger) BuilderOption {
	return func(b *TopologyBuilder) {
		b.logger = logger
	}
}

func NewTopologyBuilder(
	sd ServiceDiscovery,
	mp MetricsProvider,
	tp TraceProvider,
	opts ...BuilderOption,
) *TopologyBuilder {
	b := &TopologyBuilder{
		graph:           NewTopologyGraph(),
		serviceDiscovery: sd,
		metricsProvider:  mp,
		traceProvider:    tp,
		updateInterval:   30 * time.Second,
		logger:           logrus.StandardLogger(),
	}

	for _, opt := range opts {
		opt(b)
	}

	return b
}

func (b *TopologyBuilder) Start(ctx context.Context) error {
	b.ctx, b.cancel = context.WithCancel(ctx)

	if err := b.BuildFull(); err != nil {
		b.logger.WithError(err).Warn("initial full build failed, will retry")
	}

	b.wg.Add(1)
	go b.updateLoop()

	if b.serviceDiscovery != nil {
		b.wg.Add(1)
		go b.watchServices()
	}

	return nil
}

func (b *TopologyBuilder) Stop() {
	if b.cancel != nil {
		b.cancel()
	}
	b.wg.Wait()
}

func (b *TopologyBuilder) GetGraph() *TopologyGraph {
	return b.graph
}

func (b *TopologyBuilder) BuildFull() error {
	ctx := b.ctx
	if ctx == nil {
		ctx = context.Background()
	}

	b.logger.Info("starting full topology build")

	if err := b.buildFromServiceDiscovery(ctx); err != nil {
		b.logger.WithError(err).Warn("build from service discovery failed")
	}

	if err := b.buildFromMetrics(ctx); err != nil {
		b.logger.WithError(err).Warn("build from metrics failed")
	}

	if err := b.buildFromTraces(ctx); err != nil {
		b.logger.WithError(err).Warn("build from traces failed")
	}

	b.updateHealthScores()

	b.logger.WithFields(logrus.Fields{
		"nodes": len(b.graph.Nodes),
		"edges": len(b.graph.Edges),
	}).Info("full topology build completed")

	return nil
}

func (b *TopologyBuilder) buildFromServiceDiscovery(ctx context.Context) error {
	if b.serviceDiscovery == nil {
		return nil
	}

	services, err := b.serviceDiscovery.ListServices(ctx)
	if err != nil {
		return err
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	for _, svc := range services {
		node := &Node{
			Name:        svc.Name,
			Namespace:   svc.Namespace,
			Type:        svc.Type,
			Metadata:    svc.Metadata,
			LastUpdated: time.Now(),
		}
		key := nodeKey(svc.Namespace, svc.Name)
		b.graph.Nodes[key] = node
	}

	b.graph.UpdatedAt = time.Now()
	return nil
}

func (b *TopologyBuilder) buildFromMetrics(ctx context.Context) error {
	if b.metricsProvider == nil {
		return nil
	}

	relations, err := b.metricsProvider.ListServiceCallRelations(ctx)
	if err != nil {
		return err
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	for _, rel := range relations {
		b.ensureNode(rel.SourceNamespace, rel.Source, NodeTypeService)
		b.ensureNode(rel.TargetNamespace, rel.Target, NodeTypeService)

		edgeMetrics, err := b.metricsProvider.GetEdgeMetrics(
			ctx, rel.SourceNamespace, rel.Source,
			rel.TargetNamespace, rel.Target,
		)
		if err != nil {
			continue
		}

		edge := &Edge{
			Source:          rel.Source,
			SourceNamespace: rel.SourceNamespace,
			Target:          rel.Target,
			TargetNamespace: rel.TargetNamespace,
			QPS:             edgeMetrics.QPS,
			LatencyP50:      edgeMetrics.LatencyP50,
			LatencyP99:      edgeMetrics.LatencyP99,
			ErrorRate:       edgeMetrics.ErrorRate,
			CallCount:       edgeMetrics.CallCount,
			ErrorCount:      edgeMetrics.ErrorCount,
			LastUpdated:     time.Now(),
		}
		b.graph.Edges[edge.ID()] = edge
	}

	b.updateNodeMetricsFromEdges()
	b.graph.UpdatedAt = time.Now()
	return nil
}

func (b *TopologyBuilder) buildFromTraces(ctx context.Context) error {
	if b.traceProvider == nil {
		return nil
	}

	nodes := b.graph.GetAllNodes()
	lookback := b.updateInterval * 3

	for _, node := range nodes {
		deps, err := b.traceProvider.GetServiceDependencies(ctx, node.Namespace, node.Name, lookback)
		if err != nil {
			continue
		}

		b.mu.Lock()
		for _, dep := range deps {
			b.ensureNode(dep.ChildNamespace, dep.ChildService, NodeTypeService)

			edge := &Edge{
				Source:          dep.ParentService,
				SourceNamespace: dep.ParentNamespace,
				Target:          dep.ChildService,
				TargetNamespace: dep.ChildNamespace,
				CallCount:       dep.CallCount,
				ErrorCount:      dep.ErrorCount,
				LatencyP50:      dep.AvgLatency,
				LatencyP99:      dep.P99Latency,
				LastUpdated:     time.Now(),
			}
			if dep.CallCount > 0 {
				edge.ErrorRate = float64(dep.ErrorCount) / float64(dep.CallCount)
			}
			b.graph.Edges[edge.ID()] = edge
		}
		b.mu.Unlock()
	}

	b.mu.Lock()
	b.updateNodeMetricsFromEdges()
	b.graph.UpdatedAt = time.Now()
	b.mu.Unlock()

	return nil
}

func (b *TopologyBuilder) ensureNode(namespace, name string, nodeType NodeType) {
	key := nodeKey(namespace, name)
	if _, exists := b.graph.Nodes[key]; !exists {
		b.graph.Nodes[key] = &Node{
			Name:        name,
			Namespace:   namespace,
			Type:        nodeType,
			Metadata:    make(map[string]string),
			LastUpdated: time.Now(),
		}
	}
}

func (b *TopologyBuilder) updateNodeMetricsFromEdges() {
	nodeStats := make(map[string]*struct {
		totalQPS    float64
		totalCalls  uint64
		totalErrors uint64
		latencies   []float64
		p99Latencies []float64
	})

	for _, edge := range b.graph.Edges {
		targetKey := nodeKey(edge.TargetNamespace, edge.Target)
		if _, exists := nodeStats[targetKey]; !exists {
			nodeStats[targetKey] = &struct {
				totalQPS     float64
				totalCalls   uint64
				totalErrors  uint64
				latencies    []float64
				p99Latencies []float64
			}{}
		}
		stats := nodeStats[targetKey]
		stats.totalQPS += edge.QPS
		stats.totalCalls += edge.CallCount
		stats.totalErrors += edge.ErrorCount
		stats.latencies = append(stats.latencies, edge.LatencyP50)
		stats.p99Latencies = append(stats.p99Latencies, edge.LatencyP99)
	}

	for key, stats := range nodeStats {
		if node, exists := b.graph.Nodes[key]; exists {
			node.QPS = stats.totalQPS
			if stats.totalCalls > 0 {
				node.ErrorRate = float64(stats.totalErrors) / float64(stats.totalCalls)
			}
			if len(stats.latencies) > 0 {
				var sum float64
				for _, l := range stats.latencies {
					sum += l
				}
				node.LatencyP50 = sum / float64(len(stats.latencies))
			}
			if len(stats.p99Latencies) > 0 {
				var max float64
				for _, l := range stats.p99Latencies {
					if l > max {
						max = l
					}
				}
				node.LatencyP99 = max
			}
			node.LastUpdated = time.Now()
		}
	}
}

func (b *TopologyBuilder) updateHealthScores() {
	for _, node := range b.graph.Nodes {
		node.HealthScore = calculateHealthScore(node.ErrorRate, node.LatencyP99)
	}
}

func calculateHealthScore(errorRate, latencyP99 float64) float64 {
	errorScore := 100.0
	if errorRate > 0 {
		if errorRate >= 0.5 {
			errorScore = 0
		} else {
			errorScore = 100 * (1 - errorRate*2)
		}
	}

	latencyScore := 100.0
	if latencyP99 > 100 {
		if latencyP99 >= 5000 {
			latencyScore = 0
		} else {
			latencyScore = 100 * (1 - (latencyP99-100)/4900)
		}
	}

	healthScore := errorScore*0.6 + latencyScore*0.4
	if healthScore < 0 {
		healthScore = 0
	}
	if healthScore > 100 {
		healthScore = 100
	}

	return healthScore
}

func (b *TopologyBuilder) updateLoop() {
	defer b.wg.Done()

	ticker := time.NewTicker(b.updateInterval)
	defer ticker.Stop()

	for {
		select {
		case <-b.ctx.Done():
			return
		case <-ticker.C:
			if err := b.BuildIncremental(); err != nil {
				b.logger.WithError(err).Warn("incremental build failed")
			}
		}
	}
}

func (b *TopologyBuilder) BuildIncremental() error {
	ctx := b.ctx
	if ctx == nil {
		ctx = context.Background()
	}

	b.logger.Debug("starting incremental topology update")

	if b.metricsProvider != nil {
		b.updateMetrics(ctx)
	}

	b.updateHealthScores()

	b.logger.Debug("incremental topology update completed")
	return nil
}

func (b *TopologyBuilder) updateMetrics(ctx context.Context) {
	b.mu.Lock()
	defer b.mu.Unlock()

	for key, node := range b.graph.Nodes {
		metrics, err := b.metricsProvider.GetServiceMetrics(ctx, node.Namespace, node.Name)
		if err != nil {
			continue
		}
		node.QPS = metrics.QPS
		node.LatencyP50 = metrics.LatencyP50
		node.LatencyP99 = metrics.LatencyP99
		node.ErrorRate = metrics.ErrorRate
		node.LastUpdated = time.Now()
		b.graph.Nodes[key] = node
	}

	for key, edge := range b.graph.Edges {
		metrics, err := b.metricsProvider.GetEdgeMetrics(
			ctx, edge.SourceNamespace, edge.Source,
			edge.TargetNamespace, edge.Target,
		)
		if err != nil {
			continue
		}
		edge.QPS = metrics.QPS
		edge.LatencyP50 = metrics.LatencyP50
		edge.LatencyP99 = metrics.LatencyP99
		edge.ErrorRate = metrics.ErrorRate
		edge.CallCount = metrics.CallCount
		edge.ErrorCount = metrics.ErrorCount
		edge.LastUpdated = time.Now()
		b.graph.Edges[key] = edge
	}

	b.graph.UpdatedAt = time.Now()
}

func (b *TopologyBuilder) watchServices() {
	defer b.wg.Done()

	ctx := b.ctx
	if ctx == nil {
		ctx = context.Background()
	}

	eventChan, err := b.serviceDiscovery.WatchServices(ctx)
	if err != nil {
		b.logger.WithError(err).Warn("service watch failed")
		return
	}

	for {
		select {
		case <-ctx.Done():
			return
		case event, ok := <-eventChan:
			if !ok {
				return
			}
			b.handleServiceEvent(event)
		}
	}
}

func (b *TopologyBuilder) handleServiceEvent(event ServiceEvent) {
	b.mu.Lock()
	defer b.mu.Unlock()

	key := nodeKey(event.Service.Namespace, event.Service.Name)

	switch event.Type {
	case ServiceEventAdded, ServiceEventUpdated:
		node := &Node{
			Name:        event.Service.Name,
			Namespace:   event.Service.Namespace,
			Type:        event.Service.Type,
			Metadata:    event.Service.Metadata,
			LastUpdated: time.Now(),
		}
		if existing, exists := b.graph.Nodes[key]; exists {
			node.QPS = existing.QPS
			node.LatencyP50 = existing.LatencyP50
			node.LatencyP99 = existing.LatencyP99
			node.ErrorRate = existing.ErrorRate
			node.HealthScore = existing.HealthScore
		}
		b.graph.Nodes[key] = node
		b.graph.UpdatedAt = time.Now()

	case ServiceEventRemoved:
		delete(b.graph.Nodes, key)
		for edgeID, edge := range b.graph.Edges {
			if (edge.SourceNamespace == event.Service.Namespace && edge.Source == event.Service.Name) ||
				(edge.TargetNamespace == event.Service.Namespace && edge.Target == event.Service.Name) {
				delete(b.graph.Edges, edgeID)
			}
		}
		b.graph.UpdatedAt = time.Now()
	}
}
