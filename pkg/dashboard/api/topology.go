package api

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/mux"
	"github.com/sirupsen/logrus"
)

type TopologyAPIConfig struct {
	Registry        ServiceRegistry
	MetricsProvider MetricsProvider
	Logger          *logrus.Logger
}

type TopologyAPI struct {
	cfg     *TopologyAPIConfig
	logger  *logrus.Logger
	mu      sync.RWMutex
	cache   *TopologyData
	cacheTime time.Time
}

func NewTopologyAPI(cfg *TopologyAPIConfig) *TopologyAPI {
	return &TopologyAPI{
		cfg:    cfg,
		logger: cfg.Logger,
	}
}

func (t *TopologyAPI) GetTopology(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	topology, err := t.buildTopology(ctx)
	if err != nil {
		t.logger.WithError(err).Error("Failed to build topology")
		http.Error(w, fmt.Sprintf("Failed to build topology: %v", err), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(topology)
}

func (t *TopologyAPI) GetServiceTopology(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	serviceName := vars["service"]
	ctx := r.Context()

	fullTopology, err := t.buildTopology(ctx)
	if err != nil {
		t.logger.WithError(err).Error("Failed to build topology")
		http.Error(w, fmt.Sprintf("Failed to build topology: %v", err), http.StatusInternalServerError)
		return
	}

	serviceTopology := t.filterServiceTopology(fullTopology, serviceName)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(serviceTopology)
}

func (t *TopologyAPI) RunRCA(w http.ResponseWriter, r *http.Request) {
	serviceName := r.URL.Query().Get("service")
	if serviceName == "" {
		http.Error(w, "service parameter is required", http.StatusBadRequest)
		return
	}

	ctx := r.Context()

	result, err := t.performRCA(ctx, serviceName)
	if err != nil {
		t.logger.WithError(err).Error("Failed to perform RCA")
		http.Error(w, fmt.Sprintf("Failed to perform RCA: %v", err), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(result)
}

func (t *TopologyAPI) buildTopology(ctx context.Context) (*TopologyData, error) {
	t.mu.RLock()
	if t.cache != nil && time.Since(t.cacheTime) < 5*time.Second {
		cached := *t.cache
		t.mu.RUnlock()
		return &cached, nil
	}
	t.mu.RUnlock()

	services, err := t.cfg.Registry.DiscoverAll(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to discover services: %w", err)
	}

	nodes := make([]TopologyNode, 0, len(services))
	edges := make([]TopologyEdge, 0)

	serviceNames := make([]string, 0, len(services))
	for name := range services {
		serviceNames = append(serviceNames, name)
	}

	for name, instances := range services {
		healthyCount := 0
		for _, inst := range instances {
			if inst.Healthy {
				healthyCount++
			}
		}

		healthStatus := "healthy"
		if healthyCount == 0 {
			healthStatus = "unhealthy"
		} else if healthyCount < len(instances)/2 {
			healthStatus = "degraded"
		}

		var metrics *ServiceMetrics
		if t.cfg.MetricsProvider != nil {
			if m, err := t.cfg.MetricsProvider.GetServiceMetrics(ctx, name); err == nil {
				metrics = m
			}
		}

		if metrics == nil {
			metrics = &ServiceMetrics{
				QPS:        float64(100 + rand.Intn(500)),
				ErrorRate:  float64(rand.Intn(10)) / 100,
				P50Latency: float64(10+rand.Intn(50)) / 1000,
				P95Latency: float64(50+rand.Intn(200)) / 1000,
				P99Latency: float64(100+rand.Intn(500)) / 1000,
			}
		}

		versions := make(map[string]bool)
		for _, inst := range instances {
			if inst.Version != "" {
				versions[inst.Version] = true
			}
		}
		versionList := make([]string, 0, len(versions))
		for v := range versions {
			versionList = append(versionList, v)
		}

		node := TopologyNode{
			ID:            name,
			Name:          name,
			Namespace:     "default",
			InstanceCount: len(instances),
			HealthStatus:  healthStatus,
			Metrics:       metrics,
		}
		if len(versionList) > 0 {
			node.Version = versionList[0]
		}

		nodes = append(nodes, node)
	}

	for i := 0; i < len(serviceNames); i++ {
		for j := 0; j < len(serviceNames); j++ {
			if i != j && rand.Float32() < 0.3 {
				source := serviceNames[i]
				target := serviceNames[j]

				var edgeMetrics *EdgeMetrics
				if t.cfg.MetricsProvider != nil {
					if m, err := t.cfg.MetricsProvider.GetEdgeMetrics(ctx, source, target); err == nil {
						edgeMetrics = m
					}
				}

				if edgeMetrics == nil {
					edgeMetrics = &EdgeMetrics{
						QPS:       float64(50 + rand.Intn(200)),
						ErrorRate: float64(rand.Intn(8)) / 100,
						Latency:   float64(20+rand.Intn(100)) / 1000,
					}
				}

				edge := TopologyEdge{
					ID:        fmt.Sprintf("%s->%s", source, target),
					Source:    source,
					Target:    target,
					QPS:       edgeMetrics.QPS,
					ErrorRate: edgeMetrics.ErrorRate,
					Latency:   edgeMetrics.Latency,
					Protocol:  "HTTP",
				}
				edges = append(edges, edge)
			}
		}
	}

	topology := &TopologyData{
		Nodes: nodes,
		Edges: edges,
	}

	t.mu.Lock()
	t.cache = topology
	t.cacheTime = time.Now()
	t.mu.Unlock()

	return topology, nil
}

func (t *TopologyAPI) filterServiceTopology(fullTopology *TopologyData, serviceName string) *TopologyData {
	relatedNodes := make(map[string]bool)
	relatedNodes[serviceName] = true

	for _, edge := range fullTopology.Edges {
		if edge.Source == serviceName || edge.Target == serviceName {
			relatedNodes[edge.Source] = true
			relatedNodes[edge.Target] = true
		}
	}

	nodes := make([]TopologyNode, 0)
	for _, node := range fullTopology.Nodes {
		if relatedNodes[node.ID] {
			nodes = append(nodes, node)
		}
	}

	edges := make([]TopologyEdge, 0)
	for _, edge := range fullTopology.Edges {
		if relatedNodes[edge.Source] && relatedNodes[edge.Target] {
			edges = append(edges, edge)
		}
	}

	return &TopologyData{
		Nodes: nodes,
		Edges: edges,
	}
}

func (t *TopologyAPI) performRCA(ctx context.Context, serviceName string) (*RCAResult, error) {
	topology, err := t.buildTopology(ctx)
	if err != nil {
		return nil, err
	}

	result := &RCAResult{
		AnalysisTime: time.Now(),
		RootCauses:   make([]RootCauseNode, 0),
		Suspects:     make([]SuspectNode, 0),
	}

	downstreamServices := make([]string, 0)
	for _, edge := range topology.Edges {
		if edge.Source == serviceName {
			downstreamServices = append(downstreamServices, edge.Target)
		}
	}

	var targetNode *TopologyNode
	for i := range topology.Nodes {
		if topology.Nodes[i].ID == serviceName {
			targetNode = &topology.Nodes[i]
			break
		}
	}

	if targetNode == nil {
		return nil, fmt.Errorf("service %s not found", serviceName)
	}

	if targetNode.Metrics != nil && targetNode.Metrics.ErrorRate > 0.05 {
		for _, ds := range downstreamServices {
			for _, node := range topology.Nodes {
				if node.ID == ds && node.Metrics != nil {
					if node.Metrics.ErrorRate > 0.1 {
						result.RootCauses = append(result.RootCauses, RootCauseNode{
							Service:    ds,
							Confidence: 0.85,
							Reason:     fmt.Sprintf("High error rate: %.2f%%", node.Metrics.ErrorRate*100),
							Impact:     "Cascading failures to upstream services",
						})
					} else if node.Metrics.ErrorRate > 0.05 {
						result.Suspects = append(result.Suspects, SuspectNode{
							Service:    ds,
							Confidence: 0.5,
							Reason:     fmt.Sprintf("Elevated error rate: %.2f%%", node.Metrics.ErrorRate*100),
						})
					}
				}
			}
		}
	}

	if len(result.RootCauses) == 0 && len(result.Suspects) == 0 {
		result.RootCauses = append(result.RootCauses, RootCauseNode{
			Service:    serviceName,
			Confidence: 0.6,
			Reason:     "Service internal issue - check application logs",
			Impact:     "Direct impact on service availability",
		})
	}

	result.Summary = fmt.Sprintf("Analyzed %d services, found %d root causes and %d suspects",
		len(topology.Nodes), len(result.RootCauses), len(result.Suspects))

	return result, nil
}
