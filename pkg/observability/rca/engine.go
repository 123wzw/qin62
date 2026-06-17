package rca

import (
	"context"
	"sync"
	"time"

	"github.com/lightmesh/lightmesh/pkg/observability/topology"
	"github.com/sirupsen/logrus"
)

type RCAEngine struct {
	mu              sync.RWMutex
	anomalyDetector *AnomalyDetector
	logger          *logrus.Logger
	maxDepth        int
	maxRootCauses   int
	minConfidence   float64
}

type EngineOption func(*RCAEngine)

func WithMaxDepth(depth int) EngineOption {
	return func(e *RCAEngine) {
		e.maxDepth = depth
	}
}

func WithMaxRootCauses(max int) EngineOption {
	return func(e *RCAEngine) {
		e.maxRootCauses = max
	}
}

func WithMinConfidence(conf float64) EngineOption {
	return func(e *RCAEngine) {
		e.minConfidence = conf
	}
}

func WithLogger(logger *logrus.Logger) EngineOption {
	return func(e *RCAEngine) {
		e.logger = logger
	}
}

func WithAnomalyDetector(detector *AnomalyDetector) EngineOption {
	return func(e *RCAEngine) {
		e.anomalyDetector = detector
	}
}

func NewRCAEngine(opts ...EngineOption) *RCAEngine {
	e := &RCAEngine{
		anomalyDetector: NewAnomalyDetector(),
		logger:          logrus.StandardLogger(),
		maxDepth:        5,
		maxRootCauses:   5,
		minConfidence:   15.0,
	}

	for _, opt := range opts {
		opt(e)
	}

	return e
}

func (e *RCAEngine) Analyze(
	ctx context.Context,
	graph *topology.TopologyGraph,
	anomalousNS, anomalousService string,
) (*RCAResult, error) {
	startTime := time.Now()

	e.logger.WithFields(logrus.Fields{
		"service":   anomalousService,
		"namespace": anomalousNS,
	}).Info("starting RCA analysis")

	result := &RCAResult{
		AnomalousService:   anomalousService,
		AnomalousNamespace: anomalousNS,
		AnalyzedAt:         time.Now(),
	}

	if graph == nil {
		return result, nil
	}

	analyzer := NewDependencyAnalyzer(graph)

	candidates := analyzer.FindRootCandidates(
		anomalousNS, anomalousService,
		e.maxDepth,
		e.anomalyDetector,
	)

	independentRoots := analyzer.FindIndependentRoots(candidates, e.maxRootCauses)

	var rootCauses []*RootCause
	totalImpactScope := 0

	for i, candidate := range independentRoots {
		if candidate.Confidence < e.minConfidence {
			continue
		}

		rc := e.buildRootCause(analyzer, candidate, anomalousNS, anomalousService, i+1)
		rootCauses = append(rootCauses, rc)
		totalImpactScope += rc.ImpactScope
	}

	result.RootCauses = rootCauses
	result.TotalImpactScope = totalImpactScope
	result.SortByConfidence()
	result.DurationMs = time.Since(startTime).Milliseconds()

	e.logger.WithFields(logrus.Fields{
		"rootCauses":     len(rootCauses),
		"durationMs":     result.DurationMs,
		"totalImpactScope": totalImpactScope,
	}).Info("RCA analysis completed")

	return result, nil
}

func (e *RCAEngine) buildRootCause(
	analyzer *DependencyAnalyzer,
	candidate *RootCandidate,
	anomalousNS, anomalousService string,
	rank int,
) *RootCause {
	rc := &RootCause{
		Service:    candidate.Service,
		Namespace:  candidate.Namespace,
		Confidence: candidate.Confidence,
		Rank:       rank,
		ImpactScope: candidate.ImpactScope,
		DependencyDepth: candidate.Depth,
	}

	rc.Evidences = e.buildEvidences(candidate, analyzer, anomalousNS, anomalousService)

	impactPaths := analyzer.BuildImpactPaths(
		candidate.Namespace, candidate.Service,
		anomalousNS, anomalousService,
		e.maxDepth,
	)
	rc.ImpactPaths = convertImpactPaths(impactPaths)

	rc.Recommendations = generateRecommendations(rc)

	return rc
}

func (e *RCAEngine) buildEvidences(
	candidate *RootCandidate,
	analyzer *DependencyAnalyzer,
	anomalousNS, anomalousService string,
) []*Evidence {
	var evidences []*Evidence

	if candidate.ErrorRate > 0.01 {
		errorBaseline := MetricsBaseline{}
		if e.anomalyDetector != nil {
			if bl, ok := e.anomalyDetector.GetErrorRateBaseline(candidate.Namespace, candidate.Service); ok {
				errorBaseline = bl
			}
		}

		zScore := CalculateZScore(candidate.ErrorRate, errorBaseline.Mean, errorBaseline.StdDev)
		if zScore == 0 && candidate.ErrorRate > 0.05 {
			zScore = 2.0
		}

		evidences = append(evidences, &Evidence{
			Type:        EvidenceTypeErrorRateSpike,
			Description: "服务错误率显著升高",
			Severity:    calculateSeverity(zScore),
			Value:       candidate.ErrorRate,
			Baseline:    errorBaseline.Mean,
			ZScore:      zScore,
			Service:     candidate.Service,
			Namespace:   candidate.Namespace,
		})
	}

	if candidate.LatencyP99 > 500 {
		latencyBaseline := MetricsBaseline{}
		if e.anomalyDetector != nil {
			if bl, ok := e.anomalyDetector.GetLatencyBaseline(candidate.Namespace, candidate.Service); ok {
				latencyBaseline = bl
			}
		}

		zScore := CalculateZScore(candidate.LatencyP99, latencyBaseline.Mean, latencyBaseline.StdDev)
		if zScore == 0 && candidate.LatencyP99 > 1000 {
			zScore = 2.0
		}

		evidences = append(evidences, &Evidence{
			Type:        EvidenceTypeLatencySpike,
			Description: "服务延迟P99显著升高",
			Severity:    calculateSeverity(zScore),
			Value:       candidate.LatencyP99,
			Baseline:    latencyBaseline.Mean,
			ZScore:      zScore,
			Service:     candidate.Service,
			Namespace:   candidate.Namespace,
		})
	}

	if candidate.Depth > 0 {
		evidences = append(evidences, &Evidence{
			Type:        EvidenceTypeUpstreamRoot,
			Description: "位于异常服务上游，可能是故障源头",
			Severity:    SeverityMedium,
			Value:       float64(candidate.Depth),
			Service:     candidate.Service,
			Namespace:   candidate.Namespace,
		})
	}

	if candidate.ImpactScope > 0 {
		evidences = append(evidences, &Evidence{
			Type:        EvidenceTypeDownstreamImpact,
			Description: "故障影响范围较大，涉及多个下游服务",
			Severity:    SeverityHigh,
			Value:       float64(candidate.ImpactScope),
			Service:     candidate.Service,
			Namespace:   candidate.Namespace,
		})
	}

	if candidate.Depth > 0 {
		downstreamEdges := analyzer.graph.GetDownstreamEdges(candidate.Namespace, candidate.Service)
		for _, edge := range downstreamEdges {
			if edge.ErrorRate > 0.05 {
				evidences = append(evidences, &Evidence{
					Type:        EvidenceTypeDependencyIssue,
					Description: "下游调用边存在高错误率",
					Severity:    SeverityMedium,
					Value:       edge.ErrorRate,
					Service:     edge.Target,
					Namespace:   edge.TargetNamespace,
				})
				break
			}
		}
	}

	return evidences
}

func convertImpactPaths(paths []*ImpactPath) []*ImpactPath {
	result := make([]*ImpactPath, 0, len(paths))
	for _, p := range paths {
		nodes := make([]ImpactNode, 0, len(p.Nodes))
		for _, n := range p.Nodes {
			nodes = append(nodes, ImpactNode{
				Service:   n.Service,
				Namespace: n.Namespace,
			})
		}
		result = append(result, &ImpactPath{
			Nodes:  nodes,
			Impact: p.TotalErrorRate,
		})
	}
	return result
}

func (e *RCAEngine) GetAnomalyDetector() *AnomalyDetector {
	return e.anomalyDetector
}

func (e *RCAEngine) RecordMetrics(namespace, service string, errorRate, latencyP99, qps float64) {
	if e.anomalyDetector != nil {
		e.anomalyDetector.RecordMetrics(namespace, service, errorRate, latencyP99, qps)
	}
}

func (e *RCAEngine) DetectAndAnalyze(
	ctx context.Context,
	graph *topology.TopologyGraph,
	namespace, service string,
) (*RCAResult, bool, error) {
	node, exists := graph.GetNode(namespace, service)
	if !exists {
		return nil, false, nil
	}

	e.RecordMetrics(namespace, service, node.ErrorRate, node.LatencyP99, node.QPS)

	if !e.anomalyDetector.IsServiceAnomalous(namespace, service) {
		return nil, false, nil
	}

	result, err := e.Analyze(ctx, graph, namespace, service)
	if err != nil {
		return nil, false, err
	}

	return result, true, nil
}

func (e *RCAEngine) BatchAnalyze(
	ctx context.Context,
	graph *topology.TopologyGraph,
	threshold float64,
) ([]*RCAResult, error) {
	nodes := graph.GetAllNodes()

	var results []*RCAResult
	var mu sync.Mutex
	var wg sync.WaitGroup

	semaphore := make(chan struct{}, 10)

	for _, node := range nodes {
		if node.ErrorRate < threshold {
			continue
		}

		wg.Add(1)
		semaphore <- struct{}{}

		go func(n *topology.Node) {
			defer wg.Done()
			defer func() { <-semaphore }()

			result, err := e.Analyze(ctx, graph, n.Namespace, n.Name)
			if err != nil {
				e.logger.WithError(err).Warn("RCA analysis failed for service: ", n.Name)
				return
			}

			if len(result.RootCauses) > 0 {
				mu.Lock()
				results = append(results, result)
				mu.Unlock()
			}
		}(node)
	}

	wg.Wait()

	return results, nil
}
