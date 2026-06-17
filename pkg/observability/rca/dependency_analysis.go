package rca

import (
	"math"
	"sort"

	"github.com/lightmesh/lightmesh/pkg/observability/topology"
)

type DependencyAnalyzer struct {
	graph *topology.TopologyGraph
}

func NewDependencyAnalyzer(graph *topology.TopologyGraph) *DependencyAnalyzer {
	return &DependencyAnalyzer{
		graph: graph,
	}
}

type UpstreamDependency struct {
	Service       string
	Namespace     string
	Depth         int
	ErrorRate     float64
	LatencyP99    float64
	AnomalyScore  float64
	IsDirect      bool
	CallCount     uint64
	EdgeErrorRate float64
}

type DownstreamImpact struct {
	Service       string
	Namespace     string
	Depth         int
	ImpactScore   float64
	AffectedQPS   float64
	EdgeErrorRate float64
}

type DependencyPath struct {
	Nodes []PathNode
	TotalErrorRate float64
	MaxLatencyP99  float64
}

type PathNode struct {
	Service   string
	Namespace string
}

func (da *DependencyAnalyzer) FindUpstreamDependencies(namespace, service string, maxDepth int) []*UpstreamDependency {
	visited := make(map[string]*UpstreamDependency)
	da.dfsUpstream(namespace, service, 0, maxDepth, visited, true)

	result := make([]*UpstreamDependency, 0, len(visited))
	for _, dep := range visited {
		if !(dep.Service == service && dep.Namespace == namespace) {
			result = append(result, dep)
		}
	}

	sort.Slice(result, func(i, j int) bool {
		return result[i].AnomalyScore > result[j].AnomalyScore
	})

	return result
}

func (da *DependencyAnalyzer) dfsUpstream(
	namespace, service string,
	depth, maxDepth int,
	visited map[string]*UpstreamDependency,
	isDirect bool,
) {
	key := namespace + "/" + service
	if depth > maxDepth {
		return
	}

	if existing, exists := visited[key]; exists {
		if depth < existing.Depth {
			existing.Depth = depth
			existing.IsDirect = isDirect
		}
		return
	}

	node, exists := da.graph.GetNode(namespace, service)
	if !exists {
		return
	}

	anomalyScore := calculateAnomalyScore(node.ErrorRate, node.LatencyP99)

	dep := &UpstreamDependency{
		Service:      service,
		Namespace:    namespace,
		Depth:        depth,
		ErrorRate:    node.ErrorRate,
		LatencyP99:   node.LatencyP99,
		AnomalyScore: anomalyScore,
		IsDirect:     isDirect,
	}
	visited[key] = dep

	if depth >= maxDepth {
		return
	}

	upstreamEdges := da.graph.GetUpstreamEdges(namespace, service)
	for _, edge := range upstreamEdges {
		dep.CallCount += edge.CallCount
		if edge.ErrorRate > dep.EdgeErrorRate {
			dep.EdgeErrorRate = edge.ErrorRate
		}
		da.dfsUpstream(edge.SourceNamespace, edge.Source, depth+1, maxDepth, visited, false)
	}
}

func (da *DependencyAnalyzer) FindDownstreamImpacts(namespace, service string, maxDepth int) []*DownstreamImpact {
	visited := make(map[string]*DownstreamImpact)
	da.dfsDownstream(namespace, service, 0, maxDepth, visited, 1.0)

	result := make([]*DownstreamImpact, 0, len(visited))
	for _, impact := range visited {
		if !(impact.Service == service && impact.Namespace == namespace) {
			result = append(result, impact)
		}
	}

	sort.Slice(result, func(i, j int) bool {
		return result[i].ImpactScore > result[j].ImpactScore
	})

	return result
}

func (da *DependencyAnalyzer) dfsDownstream(
	namespace, service string,
	depth, maxDepth int,
	visited map[string]*DownstreamImpact,
	impactFactor float64,
) {
	key := namespace + "/" + service
	if depth > maxDepth {
		return
	}

	node, exists := da.graph.GetNode(namespace, service)
	if !exists {
		return
	}

	if existing, exists := visited[key]; exists {
		if depth < existing.Depth {
			existing.Depth = depth
		}
		if impactFactor*node.ErrorRate > existing.ImpactScore {
			existing.ImpactScore = impactFactor * node.ErrorRate
		}
		return
	}

	impact := &DownstreamImpact{
		Service:     service,
		Namespace:   namespace,
		Depth:       depth,
		ImpactScore: impactFactor * node.ErrorRate,
		AffectedQPS: node.QPS,
	}
	visited[key] = impact

	if depth >= maxDepth {
		return
	}

	downstreamEdges := da.graph.GetDownstreamEdges(namespace, service)
	for _, edge := range downstreamEdges {
		if edge.ErrorRate > impact.EdgeErrorRate {
			impact.EdgeErrorRate = edge.ErrorRate
		}
		nextFactor := impactFactor * 0.7
		da.dfsDownstream(edge.TargetNamespace, edge.Target, depth+1, maxDepth, visited, nextFactor)
	}
}

func (da *DependencyAnalyzer) FindRootCandidates(
	anomalousNS, anomalousService string,
	maxDepth int,
	detector *AnomalyDetector,
) []*RootCandidate {
	upstreamDeps := da.FindUpstreamDependencies(anomalousNS, anomalousService, maxDepth)

	var candidates []*RootCandidate

	for _, dep := range upstreamDeps {
		anomalyScore := dep.AnomalyScore
		if detector != nil {
			score := detector.GetAnomalyScore(dep.Namespace, dep.Service)
			if score > anomalyScore {
				anomalyScore = score
			}
		}

		downstreamImpacts := da.FindDownstreamImpacts(dep.Namespace, dep.Service, maxDepth)
		impactScope := len(downstreamImpacts)

		confidence := da.calculateRootConfidence(dep, anomalyScore, impactScope)

		if confidence > 10 {
			candidates = append(candidates, &RootCandidate{
				Service:      dep.Service,
				Namespace:    dep.Namespace,
				Confidence:   confidence,
				AnomalyScore: anomalyScore,
				Depth:        dep.Depth,
				ImpactScope:  impactScope,
				ErrorRate:    dep.ErrorRate,
				LatencyP99:   dep.LatencyP99,
			})
		}
	}

	anomalousNode, _ := da.graph.GetNode(anomalousNS, anomalousService)
	anomalousScore := calculateAnomalyScore(anomalousNode.ErrorRate, anomalousNode.LatencyP99)
	if detector != nil {
		score := detector.GetAnomalyScore(anomalousNS, anomalousService)
		if score > anomalousScore {
			anomalousScore = score
		}
	}

	downstreamImpacts := da.FindDownstreamImpacts(anomalousNS, anomalousService, maxDepth)
	selfConfidence := da.calculateSelfRootConfidence(anomalousNode, anomalousScore, len(downstreamImpacts))
	if selfConfidence > 20 {
		candidates = append(candidates, &RootCandidate{
			Service:      anomalousService,
			Namespace:    anomalousNS,
			Confidence:   selfConfidence,
			AnomalyScore: anomalousScore,
			Depth:        0,
			ImpactScope:  len(downstreamImpacts),
			ErrorRate:    anomalousNode.ErrorRate,
			LatencyP99:   anomalousNode.LatencyP99,
			IsSelf:       true,
		})
	}

	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].Confidence > candidates[j].Confidence
	})

	return candidates
}

type RootCandidate struct {
	Service      string
	Namespace    string
	Confidence   float64
	AnomalyScore float64
	Depth        int
	ImpactScope  int
	ErrorRate    float64
	LatencyP99   float64
	IsSelf       bool
}

func (da *DependencyAnalyzer) calculateRootConfidence(dep *UpstreamDependency, anomalyScore, impactScope int) float64 {
	errorRateWeight := 0.35
	anomalyWeight := 0.25
	impactWeight := 0.25
	depthWeight := 0.15

	errorRateScore := math.Min(dep.ErrorRate*100, 100)

	anomalyScoreNorm := math.Min(anomalyScore*20, 100)

	impactScore := math.Min(float64(impactScope)*10, 100)

	depthScore := 100.0
	if dep.Depth > 0 {
		depthScore = math.Max(0, 100-float64(dep.Depth)*20)
	}

	confidence := errorRateScore*errorRateWeight +
		anomalyScoreNorm*anomalyWeight +
		impactScore*impactWeight +
		depthScore*depthWeight

	if dep.IsDirect && dep.EdgeErrorRate > 0.05 {
		confidence += 10
	}

	return math.Min(confidence, 100)
}

func (da *DependencyAnalyzer) calculateSelfRootConfidence(node *topology.Node, anomalyScore float64, impactScope int) float64 {
	if node == nil {
		return 0
	}

	errorRateScore := math.Min(node.ErrorRate*100, 100)
	anomalyScoreNorm := math.Min(anomalyScore*20, 100)
	impactScore := math.Min(float64(impactScope)*10, 100)

	confidence := errorRateScore*0.4 + anomalyScoreNorm*0.3 + impactScore*0.3

	return math.Min(confidence, 100)
}

func calculateAnomalyScore(errorRate, latencyP99 float64) float64 {
	errorScore := errorRate * 100

	latencyScore := 0.0
	if latencyP99 > 100 {
		latencyScore = (latencyP99 - 100) / 100
	}

	return math.Max(errorScore, latencyScore)
}

func (da *DependencyAnalyzer) BuildImpactPaths(
	rootNS, rootService string,
	anomalousNS, anomalousService string,
	maxDepth int,
) []*ImpactPath {
	var paths []*ImpactPath
	currentPath := []PathNode{{Service: rootService, Namespace: rootNS}}
	visited := make(map[string]bool)

	da.dfsImpactPaths(
		rootNS, rootService,
		anomalousNS, anomalousService,
		0, maxDepth,
		currentPath,
		visited,
		&paths,
	)

	sort.Slice(paths, func(i, j int) bool {
		return paths[i].TotalErrorRate > paths[j].TotalErrorRate
	})

	return paths
}

func (da *DependencyAnalyzer) dfsImpactPaths(
	currentNS, currentService string,
	targetNS, targetService string,
	depth, maxDepth int,
	path []PathNode,
	visited map[string]bool,
	paths *[]*ImpactPath,
) {
	key := currentNS + "/" + currentService
	if visited[key] {
		return
	}
	visited[key] = true

	if depth > maxDepth {
		return
	}

	if currentNS == targetNS && currentService == targetService {
		var totalErrorRate float64
		var maxLatency float64

		for i, node := range path {
			n, _ := da.graph.GetNode(node.Namespace, node.Service)
			if n != nil {
				totalErrorRate += n.ErrorRate
				if n.LatencyP99 > maxLatency {
					maxLatency = n.LatencyP99
				}
			}
			if i < len(path)-1 {
				next := path[i+1]
				edge, _ := da.graph.GetEdge(node.Namespace, node.Service, next.Namespace, next.Service)
				if edge != nil {
					totalErrorRate += edge.ErrorRate
				}
			}
		}

		pathCopy := make([]PathNode, len(path))
		copy(pathCopy, path)
		*paths = append(*paths, &ImpactPath{
			Nodes:          pathCopy,
			TotalErrorRate: totalErrorRate,
			MaxLatencyP99:  maxLatency,
		})
		visited[key] = false
		return
	}

	downstreamEdges := da.graph.GetDownstreamEdges(currentNS, currentService)
	for _, edge := range downstreamEdges {
		nextPath := append(path, PathNode{
			Service:   edge.Target,
			Namespace: edge.TargetNamespace,
		})
		da.dfsImpactPaths(
			edge.TargetNamespace, edge.Target,
			targetNS, targetService,
			depth+1, maxDepth,
			nextPath,
			visited,
			paths,
		)
	}

	visited[key] = false
}

func (da *DependencyAnalyzer) FindIndependentRoots(candidates []*RootCandidate, maxRoots int) []*RootCandidate {
	if len(candidates) == 0 {
		return nil
	}

	var independentRoots []*RootCandidate
	usedNodes := make(map[string]bool)

	for _, candidate := range candidates {
		if len(independentRoots) >= maxRoots {
			break
		}

		key := candidate.Namespace + "/" + candidate.Service
		if usedNodes[key] {
			continue
		}

		isIndependent := true
		for _, root := range independentRoots {
			if da.isOnSamePath(root.Namespace, root.Service, candidate.Namespace, candidate.Service) {
				isIndependent = false
				break
			}
		}

		if isIndependent {
			independentRoots = append(independentRoots, candidate)

			downstream := da.FindDownstreamImpacts(candidate.Namespace, candidate.Service, 5)
			for _, d := range downstream {
				usedNodes[d.Namespace+"/"+d.Service] = true
			}

			upstream := da.FindUpstreamDependencies(candidate.Namespace, candidate.Service, 3)
			for _, u := range upstream {
				usedNodes[u.Namespace+"/"+u.Service] = true
			}
		}
	}

	return independentRoots
}

func (da *DependencyAnalyzer) isOnSamePath(ns1, svc1, ns2, svc2 string) bool {
	downstream1 := da.FindDownstreamImpacts(ns1, svc1, 10)
	for _, d := range downstream1 {
		if d.Namespace == ns2 && d.Service == svc2 {
			return true
		}
	}

	downstream2 := da.FindDownstreamImpacts(ns2, svc2, 10)
	for _, d := range downstream2 {
		if d.Namespace == ns1 && d.Service == svc1 {
			return true
		}
	}

	return false
}
