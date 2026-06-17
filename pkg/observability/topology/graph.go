package topology

import (
	"sync"
	"time"
)

type NodeType string

const (
	NodeTypeService   NodeType = "service"
	NodeTypeDatabase  NodeType = "database"
	NodeTypeCache     NodeType = "cache"
	NodeTypeMQ        NodeType = "message_queue"
	NodeTypeExternal  NodeType = "external"
	NodeTypeGateway   NodeType = "gateway"
)

type Node struct {
	Name      string            `json:"name"`
	Namespace string            `json:"namespace"`
	Type      NodeType          `json:"type"`
	Metadata  map[string]string `json:"metadata,omitempty"`

	QPS        float64 `json:"qps"`
	LatencyP50 float64 `json:"latencyP50"`
	LatencyP99 float64 `json:"latencyP99"`
	ErrorRate  float64 `json:"errorRate"`
	HealthScore float64 `json:"healthScore"`

	LastUpdated time.Time `json:"lastUpdated"`
}

type Edge struct {
	Source      string `json:"source"`
	Target      string `json:"target"`
	SourceNamespace string `json:"sourceNamespace"`
	TargetNamespace string `json:"targetNamespace"`

	QPS           float64 `json:"qps"`
	LatencyP50    float64 `json:"latencyP50"`
	LatencyP99    float64 `json:"latencyP99"`
	ErrorRate     float64 `json:"errorRate"`
	CallCount     uint64  `json:"callCount"`
	ErrorCount    uint64  `json:"errorCount"`

	LastUpdated time.Time `json:"lastUpdated"`
}

func (e *Edge) ID() string {
	return e.SourceNamespace + "/" + e.Source + "->" + e.TargetNamespace + "/" + e.Target
}

type TopologyGraph struct {
	mu    sync.RWMutex
	Nodes map[string]*Node `json:"nodes"`
	Edges map[string]*Edge `json:"edges"`

	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

func NewTopologyGraph() *TopologyGraph {
	now := time.Now()
	return &TopologyGraph{
		Nodes:     make(map[string]*Node),
		Edges:     make(map[string]*Edge),
		CreatedAt: now,
		UpdatedAt: now,
	}
}

func (g *TopologyGraph) AddNode(node *Node) {
	g.mu.Lock()
	defer g.mu.Unlock()

	key := nodeKey(node.Namespace, node.Name)
	g.Nodes[key] = node
	g.UpdatedAt = time.Now()
}

func (g *TopologyGraph) GetNode(namespace, name string) (*Node, bool) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	key := nodeKey(namespace, name)
	node, exists := g.Nodes[key]
	return node, exists
}

func (g *TopologyGraph) RemoveNode(namespace, name string) {
	g.mu.Lock()
	defer g.mu.Unlock()

	key := nodeKey(namespace, name)
	delete(g.Nodes, key)

	for edgeID, edge := range g.Edges {
		if (edge.SourceNamespace == namespace && edge.Source == name) ||
			(edge.TargetNamespace == namespace && edge.Target == name) {
			delete(g.Edges, edgeID)
		}
	}
	g.UpdatedAt = time.Now()
}

func (g *TopologyGraph) AddEdge(edge *Edge) {
	g.mu.Lock()
	defer g.mu.Unlock()

	key := edge.ID()
	g.Edges[key] = edge
	g.UpdatedAt = time.Now()
}

func (g *TopologyGraph) GetEdge(sourceNS, source, targetNS, target string) (*Edge, bool) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	edge := &Edge{
		Source:          source,
		Target:          target,
		SourceNamespace: sourceNS,
		TargetNamespace: targetNS,
	}
	key := edge.ID()
	e, exists := g.Edges[key]
	return e, exists
}

func (g *TopologyGraph) RemoveEdge(sourceNS, source, targetNS, target string) {
	g.mu.Lock()
	defer g.mu.Unlock()

	edge := &Edge{
		Source:          source,
		Target:          target,
		SourceNamespace: sourceNS,
		TargetNamespace: targetNS,
	}
	key := edge.ID()
	delete(g.Edges, key)
	g.UpdatedAt = time.Now()
}

func (g *TopologyGraph) GetAllNodes() []*Node {
	g.mu.RLock()
	defer g.mu.RUnlock()

	nodes := make([]*Node, 0, len(g.Nodes))
	for _, node := range g.Nodes {
		nodes = append(nodes, node)
	}
	return nodes
}

func (g *TopologyGraph) GetAllEdges() []*Edge {
	g.mu.RLock()
	defer g.mu.RUnlock()

	edges := make([]*Edge, 0, len(g.Edges))
	for _, edge := range g.Edges {
		edges = append(edges, edge)
	}
	return edges
}

func (g *TopologyGraph) GetUpstreamEdges(namespace, name string) []*Edge {
	g.mu.RLock()
	defer g.mu.RUnlock()

	var edges []*Edge
	for _, edge := range g.Edges {
		if edge.TargetNamespace == namespace && edge.Target == name {
			edges = append(edges, edge)
		}
	}
	return edges
}

func (g *TopologyGraph) GetDownstreamEdges(namespace, name string) []*Edge {
	g.mu.RLock()
	defer g.mu.RUnlock()

	var edges []*Edge
	for _, edge := range g.Edges {
		if edge.SourceNamespace == namespace && edge.Source == name {
			edges = append(edges, edge)
		}
	}
	return edges
}

func (g *TopologyGraph) HasCycle() bool {
	g.mu.RLock()
	defer g.mu.RUnlock()

	visited := make(map[string]bool)
	recStack := make(map[string]bool)

	for key := range g.Nodes {
		if g.hasCycleDFS(key, visited, recStack) {
			return true
		}
	}
	return false
}

func (g *TopologyGraph) hasCycleDFS(nodeKey string, visited, recStack map[string]bool) bool {
	if recStack[nodeKey] {
		return true
	}
	if visited[nodeKey] {
		return false
	}

	visited[nodeKey] = true
	recStack[nodeKey] = true

	node, exists := g.Nodes[nodeKey]
	if !exists {
		recStack[nodeKey] = false
		return false
	}

	for _, edge := range g.Edges {
		if edge.SourceNamespace == node.Namespace && edge.Source == node.Name {
			targetKey := nodeKey(edge.TargetNamespace, edge.Target)
			if g.hasCycleDFS(targetKey, visited, recStack) {
				return true
			}
		}
	}

	recStack[nodeKey] = false
	return false
}

func (g *TopologyGraph) Clone() *TopologyGraph {
	g.mu.RLock()
	defer g.mu.RUnlock()

	clone := &TopologyGraph{
		Nodes:     make(map[string]*Node, len(g.Nodes)),
		Edges:     make(map[string]*Edge, len(g.Edges)),
		CreatedAt: g.CreatedAt,
		UpdatedAt: g.UpdatedAt,
	}

	for k, v := range g.Nodes {
		nodeCopy := *v
		clone.Nodes[k] = &nodeCopy
	}

	for k, v := range g.Edges {
		edgeCopy := *v
		clone.Edges[k] = &edgeCopy
	}

	return clone
}

func nodeKey(namespace, name string) string {
	return namespace + "/" + name
}
