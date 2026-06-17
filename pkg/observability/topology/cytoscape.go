package topology

import (
	"fmt"

	"github.com/lightmesh/lightmesh/pkg/observability/rca"
)

type CytoscapeElement struct {
	Data map[string]interface{} `json:"data"`
}

type CytoscapeStyle struct {
	Selector string                 `json:"selector"`
	Style    map[string]interface{} `json:"style"`
}

type CytoscapeConfig struct {
	Elements []*CytoscapeElement `json:"elements"`
	Styles   []*CytoscapeStyle   `json:"styles,omitempty"`
	Layout   map[string]interface{} `json:"layout,omitempty"`
}

type CytoscapeConverter struct {
	highlightRootCauses bool
	rootCauseServices  map[string]bool
	anomalousService   string
	anomalousNamespace string
}

type ConverterOption func(*CytoscapeConverter)

func WithRootCauseHighlight(rcaResult *rca.RCAResult) ConverterOption {
	return func(c *CytoscapeConverter) {
		c.highlightRootCauses = true
		c.rootCauseServices = make(map[string]bool)
		if rcaResult != nil {
			for _, rc := range rcaResult.RootCauses {
				key := rc.Namespace + "/" + rc.Service
				c.rootCauseServices[key] = true
			}
			c.anomalousService = rcaResult.AnomalousService
			c.anomalousNamespace = rcaResult.AnomalousNamespace
		}
	}
}

func NewCytoscapeConverter(opts ...ConverterOption) *CytoscapeConverter {
	c := &CytoscapeConverter{}

	for _, opt := range opts {
		opt(c)
	}

	return c
}

func (c *CytoscapeConverter) Convert(graph *TopologyGraph) *CytoscapeConfig {
	config := &CytoscapeConfig{
		Elements: make([]*CytoscapeElement, 0),
		Styles:   c.generateStyles(),
		Layout: map[string]interface{}{
			"name": "cola",
			"animate": true,
			"fit": true,
			"padding": 30,
		},
	}

	nodes := graph.GetAllNodes()
	for _, node := range nodes {
		config.Elements = append(config.Elements, c.convertNode(node))
	}

	edges := graph.GetAllEdges()
	for _, edge := range edges {
		config.Elements = append(config.Elements, c.convertEdge(edge))
	}

	return config
}

func (c *CytoscapeConverter) convertNode(node *Node) *CytoscapeElement {
	key := node.Namespace + "/" + node.Name

	element := &CytoscapeElement{
		Data: map[string]interface{}{
			"id":        key,
			"label":     node.Name,
			"name":      node.Name,
			"namespace": node.Namespace,
			"type":      string(node.Type),
			"qps":       node.QPS,
			"latencyP50": node.LatencyP50,
			"latencyP99": node.LatencyP99,
			"errorRate":  node.ErrorRate,
			"healthScore": node.HealthScore,
			"metadata":  node.Metadata,
		},
	}

	nodeClasses := "node"
	nodeClasses += " node-" + string(node.Type)

	if node.ErrorRate >= 0.5 {
		nodeClasses += " node-error-critical"
	} else if node.ErrorRate >= 0.2 {
		nodeClasses += " node-error-high"
	} else if node.ErrorRate >= 0.05 {
		nodeClasses += " node-error-medium"
	} else if node.ErrorRate > 0 {
		nodeClasses += " node-error-low"
	} else {
		nodeClasses += " node-healthy"
	}

	if c.highlightRootCauses {
		if c.rootCauseServices[key] {
			nodeClasses += " node-root-cause"
		}
		if c.anomalousNamespace == node.Namespace && c.anomalousService == node.Name {
			nodeClasses += " node-anomalous"
		}
	}

	element.Data["classes"] = nodeClasses

	return element
}

func (c *CytoscapeConverter) convertEdge(edge *Edge) *CytoscapeElement {
	sourceKey := edge.SourceNamespace + "/" + edge.Source
	targetKey := edge.TargetNamespace + "/" + edge.Target
	edgeID := sourceKey + "->" + targetKey

	element := &CytoscapeElement{
		Data: map[string]interface{}{
			"id":             edgeID,
			"source":         sourceKey,
			"target":         targetKey,
			"sourceService":  edge.Source,
			"sourceNamespace": edge.SourceNamespace,
			"targetService":   edge.Target,
			"targetNamespace": edge.TargetNamespace,
			"qps":             edge.QPS,
			"latencyP50":      edge.LatencyP50,
			"latencyP99":      edge.LatencyP99,
			"errorRate":       edge.ErrorRate,
			"callCount":       edge.CallCount,
			"errorCount":      edge.ErrorCount,
		},
	}

	edgeClasses := "edge"

	if edge.ErrorRate >= 0.5 {
		edgeClasses += " edge-error-critical"
	} else if edge.ErrorRate >= 0.2 {
		edgeClasses += " edge-error-high"
	} else if edge.ErrorRate >= 0.05 {
		edgeClasses += " edge-error-medium"
	} else if edge.ErrorRate > 0 {
		edgeClasses += " edge-error-low"
	} else {
		edgeClasses += " edge-healthy"
	}

	if edge.LatencyP99 >= 2000 {
		edgeClasses += " edge-latency-high"
	} else if edge.LatencyP99 >= 500 {
		edgeClasses += " edge-latency-medium"
	}

	element.Data["classes"] = edgeClasses

	return element
}

func (c *CytoscapeConverter) generateStyles() []*CytoscapeStyle {
	styles := []*CytoscapeStyle{
		{
			Selector: "node",
			Style: map[string]interface{}{
				"background-color": "#666",
				"label":           "data(label)",
				"text-valign":     "center",
				"text-halign":     "center",
				"color":           "#fff",
				"font-size":       "12px",
				"width":           "60px",
				"height":          "60px",
				"border-width":    "2px",
				"border-color":    "#333",
			},
		},
		{
			Selector: "node.node-healthy",
			Style: map[string]interface{}{
				"background-color": "#2ecc71",
				"border-color":     "#27ae60",
			},
		},
		{
			Selector: "node.node-error-low",
			Style: map[string]interface{}{
				"background-color": "#f1c40f",
				"border-color":     "#f39c12",
			},
		},
		{
			Selector: "node.node-error-medium",
			Style: map[string]interface{}{
				"background-color": "#e67e22",
				"border-color":     "#d35400",
			},
		},
		{
			Selector: "node.node-error-high",
			Style: map[string]interface{}{
				"background-color": "#e74c3c",
				"border-color":     "#c0392b",
			},
		},
		{
			Selector: "node.node-error-critical",
			Style: map[string]interface{}{
				"background-color": "#c0392b",
				"border-color":     "#962d22",
			},
		},
		{
			Selector: "node.node-service",
			Style: map[string]interface{}{
				"shape": "ellipse",
			},
		},
		{
			Selector: "node.node-database",
			Style: map[string]interface{}{
				"shape": "round-rectangle",
			},
		},
		{
			Selector: "node.node-cache",
			Style: map[string]interface{}{
				"shape": "hexagon",
			},
		},
		{
			Selector: "node.node-message_queue",
			Style: map[string]interface{}{
				"shape": "parallelogram",
			},
		},
		{
			Selector: "node.node-gateway",
			Style: map[string]interface{}{
				"shape": "diamond",
			},
		},
		{
			Selector: "node.node-external",
			Style: map[string]interface{}{
				"shape": "rectangle",
			},
		},
		{
			Selector: "edge",
			Style: map[string]interface{}{
				"width":           2,
				"line-color":      "#999",
				"target-arrow-color": "#999",
				"target-arrow-shape": "triangle",
				"curve-style":     "bezier",
				"opacity":         0.8,
			},
		},
		{
			Selector: "edge.edge-healthy",
			Style: map[string]interface{}{
				"line-color":       "#2ecc71",
				"target-arrow-color": "#2ecc71",
				"width":            2,
			},
		},
		{
			Selector: "edge.edge-error-low",
			Style: map[string]interface{}{
				"line-color":       "#f1c40f",
				"target-arrow-color": "#f1c40f",
				"width":            3,
			},
		},
		{
			Selector: "edge.edge-error-medium",
			Style: map[string]interface{}{
				"line-color":       "#e67e22",
				"target-arrow-color": "#e67e22",
				"width":            4,
			},
		},
		{
			Selector: "edge.edge-error-high",
			Style: map[string]interface{}{
				"line-color":       "#e74c3c",
				"target-arrow-color": "#e74c3c",
				"width":            5,
			},
		},
		{
			Selector: "edge.edge-error-critical",
			Style: map[string]interface{}{
				"line-color":       "#c0392b",
				"target-arrow-color": "#c0392b",
				"width":            6,
				"line-style":       "dashed",
			},
		},
		{
			Selector: "edge.edge-latency-high",
			Style: map[string]interface{}{
				"line-style": "dashed",
			},
		},
		{
			Selector: "node.node-root-cause",
			Style: map[string]interface{}{
				"border-width":    "4px",
				"border-color":    "#9b59b6",
				"border-style":    "double",
				"width":           "80px",
				"height":          "80px",
				"font-weight":     "bold",
				"font-size":       "14px",
			},
		},
		{
			Selector: "node.node-anomalous",
			Style: map[string]interface{}{
				"border-width":    "3px",
				"border-color":    "#e74c3c",
				"border-style":    "solid",
				"shadow-blur":     "20px",
				"shadow-color":    "#e74c3c",
			},
		},
	}

	return styles
}

func GenerateCytoscapeElements(graph *TopologyGraph) []*CytoscapeElement {
	converter := NewCytoscapeConverter()
	config := converter.Convert(graph)
	return config.Elements
}

func GenerateCytoscapeWithRCA(graph *TopologyGraph, rcaResult *rca.RCAResult) *CytoscapeConfig {
	converter := NewCytoscapeConverter(WithRootCauseHighlight(rcaResult))
	return converter.Convert(graph)
}

func GetEdgeColor(errorRate float64) string {
	if errorRate >= 0.5 {
		return "#c0392b"
	} else if errorRate >= 0.2 {
		return "#e74c3c"
	} else if errorRate >= 0.05 {
		return "#e67e22"
	} else if errorRate > 0 {
		return "#f1c40f"
	}
	return "#2ecc71"
}

func GetNodeColor(errorRate float64) string {
	if errorRate >= 0.5 {
		return "#c0392b"
	} else if errorRate >= 0.2 {
		return "#e74c3c"
	} else if errorRate >= 0.05 {
		return "#e67e22"
	} else if errorRate > 0 {
		return "#f1c40f"
	}
	return "#2ecc71"
}

func GetHealthColor(healthScore float64) string {
	if healthScore >= 80 {
		return "#2ecc71"
	} else if healthScore >= 60 {
		return "#f1c40f"
	} else if healthScore >= 40 {
		return "#e67e22"
	} else if healthScore >= 20 {
		return "#e74c3c"
	}
	return "#c0392b"
}

func FormatLatency(latency float64) string {
	if latency >= 1000 {
		return fmt.Sprintf("%.2fs", latency/1000)
	}
	return fmt.Sprintf("%.0fms", latency)
}

func FormatErrorRate(errorRate float64) string {
	return fmt.Sprintf("%.2f%%", errorRate*100)
}

func FormatQPS(qps float64) string {
	if qps >= 1000 {
		return fmt.Sprintf("%.1fk", qps/1000)
	}
	return fmt.Sprintf("%.0f", qps)
}
