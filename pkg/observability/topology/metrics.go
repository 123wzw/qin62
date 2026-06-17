package topology

import (
	"math"
	"sort"
	"sync"
	"time"
)

type MetricsCalculator struct {
	mu           sync.RWMutex
	history      map[string]*ServiceMetricsHistory
	maxHistory   int
}

type ServiceMetricsHistory struct {
	Timestamps  []time.Time
	QPS         []float64
	LatencyP50  []float64
	LatencyP99  []float64
	ErrorRate   []float64
}

func NewMetricsCalculator(maxHistory int) *MetricsCalculator {
	if maxHistory <= 0 {
		maxHistory = 100
	}
	return &MetricsCalculator{
		history:    make(map[string]*ServiceMetricsHistory),
		maxHistory: maxHistory,
	}
}

func (mc *MetricsCalculator) RecordMetrics(namespace, service string, node *Node) {
	mc.mu.Lock()
	defer mc.mu.Unlock()

	key := nodeKey(namespace, service)
	history, exists := mc.history[key]
	if !exists {
		history = &ServiceMetricsHistory{}
		mc.history[key] = history
	}

	history.Timestamps = append(history.Timestamps, time.Now())
	history.QPS = append(history.QPS, node.QPS)
	history.LatencyP50 = append(history.LatencyP50, node.LatencyP50)
	history.LatencyP99 = append(history.LatencyP99, node.LatencyP99)
	history.ErrorRate = append(history.ErrorRate, node.ErrorRate)

	if len(history.Timestamps) > mc.maxHistory {
		history.Timestamps = history.Timestamps[len(history.Timestamps)-mc.maxHistory:]
		history.QPS = history.QPS[len(history.QPS)-mc.maxHistory:]
		history.LatencyP50 = history.LatencyP50[len(history.LatencyP50)-mc.maxHistory:]
		history.LatencyP99 = history.LatencyP99[len(history.LatencyP99)-mc.maxHistory:]
		history.ErrorRate = history.ErrorRate[len(history.ErrorRate)-mc.maxHistory:]
	}
}

func (mc *MetricsCalculator) GetBaseline(namespace, service string) (*MetricsBaseline, bool) {
	mc.mu.RLock()
	defer mc.mu.RUnlock()

	key := nodeKey(namespace, service)
	history, exists := mc.history[key]
	if !exists || len(history.QPS) < 10 {
		return nil, false
	}

	return &MetricsBaseline{
		AvgQPS:        avg(history.QPS),
		StdQPS:        stdDev(history.QPS),
		AvgLatencyP50: avg(history.LatencyP50),
		StdLatencyP50: stdDev(history.LatencyP50),
		AvgLatencyP99: avg(history.LatencyP99),
		StdLatencyP99: stdDev(history.LatencyP99),
		AvgErrorRate:  avg(history.ErrorRate),
		StdErrorRate:  stdDev(history.ErrorRate),
	}, true
}

type MetricsBaseline struct {
	AvgQPS        float64
	StdQPS        float64
	AvgLatencyP50 float64
	StdLatencyP50 float64
	AvgLatencyP99 float64
	StdLatencyP99 float64
	AvgErrorRate  float64
	StdErrorRate  float64
}

type NodeMetricsSummary struct {
	Namespace   string
	Service     string
	QPS         float64
	LatencyP50  float64
	LatencyP99  float64
	ErrorRate   float64
	HealthScore float64

	UpstreamCount   int
	DownstreamCount int
	TotalCallCount  uint64
	TotalErrorCount uint64
}

type EdgeMetricsSummary struct {
	Source          string
	SourceNamespace string
	Target          string
	TargetNamespace string
	QPS             float64
	LatencyP50      float64
	LatencyP99      float64
	ErrorRate       float64
	CallCount       uint64
	ErrorCount      uint64
}

func CalculateNodeMetrics(graph *TopologyGraph, namespace, service string) *NodeMetricsSummary {
	node, exists := graph.GetNode(namespace, service)
	if !exists {
		return nil
	}

	upstream := graph.GetUpstreamEdges(namespace, service)
	downstream := graph.GetDownstreamEdges(namespace, service)

	var totalCallCount, totalErrorCount uint64
	for _, edge := range upstream {
		totalCallCount += edge.CallCount
		totalErrorCount += edge.ErrorCount
	}

	return &NodeMetricsSummary{
		Namespace:        namespace,
		Service:          service,
		QPS:              node.QPS,
		LatencyP50:       node.LatencyP50,
		LatencyP99:       node.LatencyP99,
		ErrorRate:        node.ErrorRate,
		HealthScore:      node.HealthScore,
		UpstreamCount:    len(upstream),
		DownstreamCount:  len(downstream),
		TotalCallCount:   totalCallCount,
		TotalErrorCount:  totalErrorCount,
	}
}

func CalculateTopServicesByErrorRate(graph *TopologyGraph, limit int) []*NodeMetricsSummary {
	nodes := graph.GetAllNodes()
	summaries := make([]*NodeMetricsSummary, 0, len(nodes))

	for _, node := range nodes {
		summaries = append(summaries, CalculateNodeMetrics(graph, node.Namespace, node.Name))
	}

	sort.Slice(summaries, func(i, j int) bool {
		return summaries[i].ErrorRate > summaries[j].ErrorRate
	})

	if limit > 0 && len(summaries) > limit {
		summaries = summaries[:limit]
	}

	return summaries
}

func CalculateTopEdgesByErrorRate(graph *TopologyGraph, limit int) []*EdgeMetricsSummary {
	edges := graph.GetAllEdges()
	summaries := make([]*EdgeMetricsSummary, 0, len(edges))

	for _, edge := range edges {
		summaries = append(summaries, &EdgeMetricsSummary{
			Source:          edge.Source,
			SourceNamespace: edge.SourceNamespace,
			Target:          edge.Target,
			TargetNamespace: edge.TargetNamespace,
			QPS:             edge.QPS,
			LatencyP50:      edge.LatencyP50,
			LatencyP99:      edge.LatencyP99,
			ErrorRate:       edge.ErrorRate,
			CallCount:       edge.CallCount,
			ErrorCount:      edge.ErrorCount,
		})
	}

	sort.Slice(summaries, func(i, j int) bool {
		return summaries[i].ErrorRate > summaries[j].ErrorRate
	})

	if limit > 0 && len(summaries) > limit {
		summaries = summaries[:limit]
	}

	return summaries
}

func CalculateTopServicesByLatency(graph *TopologyGraph, limit int) []*NodeMetricsSummary {
	nodes := graph.GetAllNodes()
	summaries := make([]*NodeMetricsSummary, 0, len(nodes))

	for _, node := range nodes {
		summaries = append(summaries, CalculateNodeMetrics(graph, node.Namespace, node.Name))
	}

	sort.Slice(summaries, func(i, j int) bool {
		return summaries[i].LatencyP99 > summaries[j].LatencyP99
	})

	if limit > 0 && len(summaries) > limit {
		summaries = summaries[:limit]
	}

	return summaries
}

func CalculateNamespaceMetrics(graph *TopologyGraph, namespace string) *NamespaceMetrics {
	nodes := graph.GetAllNodes()
	edges := graph.GetAllEdges()

	var nsNodes []*Node
	var nsEdges []*Edge
	var totalQPS, totalLatencyP99, totalErrorRate float64
	var totalCallCount, totalErrorCount uint64

	for _, node := range nodes {
		if node.Namespace == namespace {
			nsNodes = append(nsNodes, node)
			totalQPS += node.QPS
			totalErrorRate += node.ErrorRate
			if node.LatencyP99 > totalLatencyP99 {
				totalLatencyP99 = node.LatencyP99
			}
		}
	}

	for _, edge := range edges {
		if edge.SourceNamespace == namespace || edge.TargetNamespace == namespace {
			nsEdges = append(nsEdges, edge)
			totalCallCount += edge.CallCount
			totalErrorCount += edge.ErrorCount
		}
	}

	avgErrorRate := 0.0
	if len(nsNodes) > 0 {
		avgErrorRate = totalErrorRate / float64(len(nsNodes))
	}

	return &NamespaceMetrics{
		Namespace:       namespace,
		ServiceCount:    len(nsNodes),
		EdgeCount:       len(nsEdges),
		TotalQPS:        totalQPS,
		MaxLatencyP99:   totalLatencyP99,
		AvgErrorRate:    avgErrorRate,
		TotalCallCount:  totalCallCount,
		TotalErrorCount: totalErrorCount,
		HealthScore:     calculateHealthScore(avgErrorRate, totalLatencyP99),
	}
}

type NamespaceMetrics struct {
	Namespace       string
	ServiceCount    int
	EdgeCount       int
	TotalQPS        float64
	MaxLatencyP99   float64
	AvgErrorRate    float64
	TotalCallCount  uint64
	TotalErrorCount uint64
	HealthScore     float64
}

func CalculateAllNamespacesMetrics(graph *TopologyGraph) []*NamespaceMetrics {
	nodes := graph.GetAllNodes()
	namespaceSet := make(map[string]bool)

	for _, node := range nodes {
		namespaceSet[node.Namespace] = true
	}

	result := make([]*NamespaceMetrics, 0, len(namespaceSet))
	for ns := range namespaceSet {
		result = append(result, CalculateNamespaceMetrics(graph, ns))
	}

	sort.Slice(result, func(i, j int) bool {
		return result[i].HealthScore < result[j].HealthScore
	})

	return result
}

func CalculateImpactScope(graph *TopologyGraph, namespace, service string) *ImpactScope {
	visited := make(map[string]bool)
	var affectedNodes []*Node
	var affectedEdges []*Edge
	maxDepth := 0

	graph.mu.RLock()
	defer graph.mu.RUnlock()

	dfsDownstream(graph, namespace, service, visited, &affectedNodes, &affectedEdges, 0, &maxDepth)

	return &ImpactScope{
		RootService:   namespace + "/" + service,
		AffectedNodes: affectedNodes,
		AffectedEdges: affectedEdges,
		NodeCount:     len(affectedNodes),
		EdgeCount:     len(affectedEdges),
		MaxDepth:      maxDepth,
	}
}

type ImpactScope struct {
	RootService   string
	AffectedNodes []*Node
	AffectedEdges []*Edge
	NodeCount     int
	EdgeCount     int
	MaxDepth      int
}

func dfsDownstream(
	graph *TopologyGraph,
	namespace, service string,
	visited map[string]bool,
	nodes *[]*Node,
	edges *[]*Edge,
	depth int,
	maxDepth *int,
) {
	key := nodeKey(namespace, service)
	if visited[key] {
		return
	}
	visited[key] = true

	if depth > *maxDepth {
		*maxDepth = depth
	}

	node, exists := graph.Nodes[key]
	if exists {
		*nodes = append(*nodes, node)
	}

	for _, edge := range graph.Edges {
		if edge.SourceNamespace == namespace && edge.Source == service {
			*edges = append(*edges, edge)
			dfsDownstream(graph, edge.TargetNamespace, edge.Target, visited, nodes, edges, depth+1, maxDepth)
		}
	}
}

func avg(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	var sum float64
	for _, v := range values {
		sum += v
	}
	return sum / float64(len(values))
}

func stdDev(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	mean := avg(values)
	var variance float64
	for _, v := range values {
		diff := v - mean
		variance += diff * diff
	}
	variance /= float64(len(values))
	return math.Sqrt(variance)
}

func percentile(values []float64, p float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sorted := make([]float64, len(values))
	copy(sorted, values)
	sort.Float64s(sorted)

	index := int(math.Ceil(p / 100 * float64(len(sorted))))
	if index <= 0 {
		index = 1
	}
	if index > len(sorted) {
		index = len(sorted)
	}
	return sorted[index-1]
}
