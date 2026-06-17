package xdsclient

import (
	"encoding/json"
	"fmt"
	"strings"
	"text/tabwriter"

	"gopkg.in/yaml.v3"
)

type Formatter func(dump *ConfigDump) (string, error)

func GetFormatter(outputFormat string) (Formatter, error) {
	switch strings.ToLower(outputFormat) {
	case "json":
		return formatJSON, nil
	case "yaml":
		return formatYAML, nil
	case "table":
		return formatTable, nil
	default:
		return nil, fmt.Errorf("invalid output format: %s", outputFormat)
	}
}

func formatJSON(dump *ConfigDump) (string, error) {
	var prettyJSON map[string]interface{}
	if err := json.Unmarshal(dump.Data, &prettyJSON); err != nil {
		return string(dump.Data), nil
	}

	formatted, err := json.MarshalIndent(prettyJSON, "", "  ")
	if err != nil {
		return string(dump.Data), nil
	}

	return string(formatted), nil
}

func formatYAML(dump *ConfigDump) (string, error) {
	var data map[string]interface{}
	if err := json.Unmarshal(dump.Data, &data); err != nil {
		return string(dump.Data), nil
	}

	formatted, err := yaml.Marshal(data)
	if err != nil {
		return string(dump.Data), nil
	}

	return string(formatted), nil
}

func formatTable(dump *ConfigDump) (string, error) {
	var configDump struct {
		Configs []struct {
			Name   string                 `json:"name"`
			Config map[string]interface{} `json:"config"`
		} `json:"configs"`
	}

	if err := json.Unmarshal(dump.Data, &configDump); err != nil {
		return string(dump.Data), nil
	}

	var sb strings.Builder
	tw := tabwriter.NewWriter(&sb, 0, 2, 2, ' ', 0)

	fmt.Fprintf(tw, "TYPE\tNAME\tSTATUS\n")
	fmt.Fprintf(tw, "----\t----\t------\n")

	for _, cfg := range configDump.Configs {
		status := "OK"
		if strings.Contains(cfg.Name, "static_resources") {
			continue
		}

		typeName := "UNKNOWN"
		name := cfg.Name

		switch {
		case strings.Contains(name, "Listeners"):
			typeName = "LDS"
			if listeners, ok := cfg.Config["dynamic_listeners"].([]interface{}); ok {
				name = fmt.Sprintf("%d listeners", len(listeners))
			}
		case strings.Contains(name, "Routes"):
			typeName = "RDS"
			if routes, ok := cfg.Config["dynamic_route_configs"].([]interface{}); ok {
				name = fmt.Sprintf("%d route configs", len(routes))
			}
		case strings.Contains(name, "Clusters"):
			typeName = "CDS"
			if clusters, ok := cfg.Config["dynamic_active_clusters"].([]interface{}); ok {
				name = fmt.Sprintf("%d clusters", len(clusters))
			}
		case strings.Contains(name, "Endpoints"):
			typeName = "EDS"
			if endpoints, ok := cfg.Config["dynamic_endpoint_configs"].([]interface{}); ok {
				name = fmt.Sprintf("%d endpoint configs", len(endpoints))
			}
		}

		fmt.Fprintf(tw, "%s\t%s\t%s\n", typeName, name, status)
	}

	tw.Flush()

	result := fmt.Sprintf("Config Dump for pod: %s\n", dump.PodName)
	result += fmt.Sprintf("Config Type: %s\n\n", dump.ConfigType)
	result += sb.String()

	return result, nil
}

func FormatSummary(dump *ConfigDump) (string, error) {
	var summary struct {
		Configs []struct {
			Name   string                 `json:"name"`
			Config map[string]interface{} `json:"config"`
		} `json:"configs"`
	}

	if err := json.Unmarshal(dump.Data, &summary); err != nil {
		return "", err
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Config Dump Summary for %s:\n", dump.PodName))
	sb.WriteString(strings.Repeat("-", 50) + "\n")

	for _, cfg := range summary.Configs {
		name := cfg.Name
		count := 0

		switch {
		case strings.Contains(name, "Listeners"):
			if listeners, ok := cfg.Config["dynamic_listeners"].([]interface{}); ok {
				count = len(listeners)
			}
			sb.WriteString(fmt.Sprintf("  Listeners (LDS): %d\n", count))
		case strings.Contains(name, "Routes"):
			if routes, ok := cfg.Config["dynamic_route_configs"].([]interface{}); ok {
				count = len(routes)
			}
			sb.WriteString(fmt.Sprintf("  Route Configs (RDS): %d\n", count))
		case strings.Contains(name, "Clusters"):
			if clusters, ok := cfg.Config["dynamic_active_clusters"].([]interface{}); ok {
				count = len(clusters)
			}
			sb.WriteString(fmt.Sprintf("  Clusters (CDS): %d\n", count))
		case strings.Contains(name, "Endpoints"):
			if endpoints, ok := cfg.Config["dynamic_endpoint_configs"].([]interface{}); ok {
				count = len(endpoints)
			}
			sb.WriteString(fmt.Sprintf("  Endpoints (EDS): %d\n", count))
		}
	}

	return sb.String(), nil
}

type ListenerInfo struct {
	Name    string `json:"name"`
	Address string `json:"address"`
	Port    uint32 `json:"port"`
}

type ClusterInfo struct {
	Name     string   `json:"name"`
	Type     string   `json:"type"`
	Endpoints []string `json:"endpoints"`
}

type RouteInfo struct {
	Name       string   `json:"name"`
	Match      string   `json:"match"`
	RouteTo    string   `json:"route_to"`
	Weight     uint32   `json:"weight"`
}

func ParseListeners(data []byte) ([]ListenerInfo, error) {
	var result struct {
		Configs []struct {
			Config struct {
				DynamicListeners []struct {
					Name   string `json:"name"`
					ActiveState struct {
						Listener struct {
							Address struct {
								SocketAddress struct {
									Address string `json:"address"`
									Port    uint32 `json:"port_value"`
								} `json:"socket_address"`
							} `json:"address"`
						} `json:"listener"`
					} `json:"active_state"`
				} `json:"dynamic_listeners"`
			} `json:"config"`
		} `json:"configs"`
	}

	if err := json.Unmarshal(data, &result); err != nil {
		return nil, err
	}

	var listeners []ListenerInfo
	for _, cfg := range result.Configs {
		for _, dl := range cfg.Config.DynamicListeners {
			listeners = append(listeners, ListenerInfo{
				Name:    dl.Name,
				Address: dl.ActiveState.Listener.Address.SocketAddress.Address,
				Port:    dl.ActiveState.Listener.Address.SocketAddress.Port,
			})
		}
	}

	return listeners, nil
}

func ParseClusters(data []byte) ([]ClusterInfo, error) {
	var result struct {
		Configs []struct {
			Config struct {
				DynamicActiveClusters []struct {
					Cluster struct {
						Name string `json:"name"`
						Type string `json:"type"`
					} `json:"cluster"`
				} `json:"dynamic_active_clusters"`
			} `json:"config"`
		} `json:"configs"`
	}

	if err := json.Unmarshal(data, &result); err != nil {
		return nil, err
	}

	var clusters []ClusterInfo
	for _, cfg := range result.Configs {
		for _, dac := range cfg.Config.DynamicActiveClusters {
			clusters = append(clusters, ClusterInfo{
				Name: dac.Cluster.Name,
				Type: dac.Cluster.Type,
			})
		}
	}

	return clusters, nil
}

func FormatListenersTable(listeners []ListenerInfo) string {
	var sb strings.Builder
	tw := tabwriter.NewWriter(&sb, 0, 2, 2, ' ', 0)

	fmt.Fprintf(tw, "NAME\tADDRESS\tPORT\n")
	fmt.Fprintf(tw, "----\t-------\t----\n")

	for _, l := range listeners {
		fmt.Fprintf(tw, "%s\t%s\t%d\n", l.Name, l.Address, l.Port)
	}

	tw.Flush()
	return sb.String()
}

func FormatClustersTable(clusters []ClusterInfo) string {
	var sb strings.Builder
	tw := tabwriter.NewWriter(&sb, 0, 2, 2, ' ', 0)

	fmt.Fprintf(tw, "NAME\tTYPE\tENDPOINTS\n")
	fmt.Fprintf(tw, "----\t----\t----------\n")

	for _, c := range clusters {
		endpoints := strings.Join(c.Endpoints, ", ")
		if endpoints == "" {
			endpoints = "-"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\n", c.Name, c.Type, endpoints)
	}

	tw.Flush()
	return sb.String()
}
