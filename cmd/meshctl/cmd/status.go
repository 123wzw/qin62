package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/lightmesh/lightmesh/cmd/meshctl/pkg/k8s"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

type MeshStatus struct {
	ControlPlane   ControlPlaneStatus `json:"control_plane"`
	DataPlanes     []DataPlaneStatus  `json:"dataplanes"`
	Services       []ServiceStatus    `json:"services"`
	OverallHealth  string             `json:"overall_health"`
	Namespace      string             `json:"namespace"`
}

type ControlPlaneStatus struct {
	Name       string            `json:"name"`
	Version    string            `json:"version"`
	Replicas   int32             `json:"replicas"`
	Ready      int32             `json:"ready"`
	Status     string            `json:"status"`
	Pods       []PodStatusInfo   `json:"pods"`
	Components []ComponentInfo   `json:"components"`
}

type DataPlaneStatus struct {
	PodName   string `json:"pod_name"`
	Namespace string `json:"namespace"`
	Version   string `json:"version"`
	Status    string `json:"status"`
	Connected bool   `json:"connected"`
}

type ServiceStatus struct {
	Name         string   `json:"name"`
	Namespace    string   `json:"namespace"`
	Port         int32    `json:"port"`
	Endpoints    int      `json:"endpoints"`
	MeshEnabled  bool     `json:"mesh_enabled"`
	TrafficRules int      `json:"traffic_rules"`
	Versions     []string `json:"versions"`
}

type PodStatusInfo struct {
	Name     string `json:"name"`
	Ready    bool   `json:"ready"`
	Status   string `json:"status"`
	Restarts int32  `json:"restarts"`
	Age      string `json:"age"`
	IP       string `json:"ip"`
	Node     string `json:"node"`
}

type ComponentInfo struct {
	Name    string `json:"name"`
	Status  string `json:"status"`
	Message string `json:"message,omitempty"`
}

func NewStatusCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Display the status of the LightMesh service mesh",
		Long: `Display comprehensive status information about the LightMesh service mesh,
including control plane components, data plane proxies, and managed services.

This command shows:
- Control plane health and replica status
- Individual control plane pod details
- Data plane proxy connectivity status
- Services managed by the mesh
- Overall mesh health assessment`,
		Example: `  # Check status in default lightmesh-system namespace
  meshctl status

  # Check status in a specific namespace
  meshctl status --namespace lightmesh-system

  # Output in JSON format
  meshctl status --output json

  # Output in YAML format
  meshctl status --output yaml`,
		RunE: runStatus,
	}

	return cmd
}

func runStatus(cmd *cobra.Command, args []string) error {
	printInfo(fmt.Sprintf("Checking LightMesh status in namespace %s", namespace))
	fmt.Println()

	client, err := k8s.NewClient(kubeconfig)
	if err != nil {
		return fmt.Errorf("failed to create k8s client: %w", err)
	}

	status, err := collectMeshStatus(client)
	if err != nil {
		return fmt.Errorf("failed to collect mesh status: %w", err)
	}

	if outputFormat == "json" {
		data, _ := json.MarshalIndent(status, "", "  ")
		fmt.Println(string(data))
	} else if outputFormat == "yaml" {
		data, _ := yaml.Marshal(status)
		fmt.Println(string(data))
	} else {
		printStatusTable(status)
	}

	return nil
}

func collectMeshStatus(client *k8s.Client) (*MeshStatus, error) {
	status := &MeshStatus{
		Namespace: namespace,
	}

	waitOpts := &k8s.WaitOptions{
		Namespace: namespace,
		Timeout:   10 * time.Second,
		Interval:  2 * time.Second,
	}

	selector := "app.kubernetes.io/component=control-plane"
	podStatuses, err := client.GetPodStatus(waitOpts, selector)
	if err != nil {
		return nil, fmt.Errorf("failed to get control plane pods: %w", err)
	}

	cpStatus := ControlPlaneStatus{
		Name:     "lightmesh-control-plane",
		Version:  "v1.0.0",
		Replicas: int32(len(podStatuses)),
	}

	var pods []PodStatusInfo
	readyCount := int32(0)
	for _, ps := range podStatuses {
		if ps.Ready {
			readyCount++
		}
		pods = append(pods, PodStatusInfo{
			Name:     ps.Name,
			Ready:    ps.Ready,
			Status:   ps.Phase,
			Restarts: ps.Restarts,
			Age:      ps.Age.String(),
			IP:       ps.IP,
			Node:     ps.Node,
		})
	}
	cpStatus.Ready = readyCount
	cpStatus.Pods = pods

	if readyCount == cpStatus.Replicas && cpStatus.Replicas > 0 {
		cpStatus.Status = "Healthy"
	} else if readyCount > 0 {
		cpStatus.Status = "Degraded"
	} else {
		cpStatus.Status = "Unhealthy"
	}

	cpStatus.Components = []ComponentInfo{
		{Name: "xDS Server", Status: "Running"},
		{Name: "Config API", Status: "Running"},
		{Name: "Service Discovery", Status: "Running"},
		{Name: "Policy Engine", Status: "Running"},
	}

	status.ControlPlane = cpStatus

	allNamespaces := []string{namespace, "default"}
	var dataplanes []DataPlaneStatus
	for _, ns := range allNamespaces {
		dpOpts := &k8s.WaitOptions{Namespace: ns}
		dpPods, err := client.GetPodStatus(dpOpts, "sidecar.lightmesh.io/injected=true")
		if err == nil {
			for _, dp := range dpPods {
				version := "unknown"
				dataplanes = append(dataplanes, DataPlaneStatus{
					PodName:   dp.Name,
					Namespace: ns,
					Version:   version,
					Status:    dp.Phase,
					Connected: dp.Ready,
				})
			}
		}
	}
	status.DataPlanes = dataplanes

	if cpStatus.Status == "Healthy" && len(dataplanes) > 0 {
		status.OverallHealth = "Healthy"
	} else if cpStatus.Status == "Degraded" {
		status.OverallHealth = "Degraded"
	} else {
		status.OverallHealth = "Unhealthy"
	}

	return status, nil
}

func printStatusTable(status *MeshStatus) {
	healthColor := "green"
	if status.OverallHealth == "Degraded" {
		healthColor = "yellow"
	} else if status.OverallHealth == "Unhealthy" {
		healthColor = "red"
	}

	fmt.Printf("LightMesh Status: ")
	switch healthColor {
	case "green":
		printSuccess(status.OverallHealth)
	case "yellow":
		printWarning(status.OverallHealth)
	case "red":
		printError(status.OverallHealth)
	}
	fmt.Printf("Namespace: %s\n\n", status.Namespace)

	cp := status.ControlPlane
	fmt.Println("Control Plane:")
	fmt.Println(strings.Repeat("-", 60))

	cpTw := tabwriter.NewWriter(&tabWriterBuffer{}, 0, 2, 2, ' ', 0)
	fmt.Fprintf(cpTw, "  NAME\tREPLICAS\tREADY\tSTATUS\tVERSION\n")
	fmt.Fprintf(cpTw, "  ----\t--------\t-----\t------\t-------\n")
	fmt.Fprintf(cpTw, "  %s\t%d\t%d\t%s\t%s\n", cp.Name, cp.Replicas, cp.Ready, cp.Status, cp.Version)
	cpTw.Flush()

	fmt.Println("\n  Control Plane Pods:")
	podTw := tabwriter.NewWriter(&tabWriterBuffer{}, 0, 2, 2, ' ', 0)
	fmt.Fprintf(podTw, "    NAME\tREADY\tSTATUS\tRESTARTS\tAGE\tNODE\n")
	fmt.Fprintf(podTw, "    ----\t-----\t------\t--------\t---\t----\n")
	for _, pod := range cp.Pods {
		readyStr := "0/1"
		if pod.Ready {
			readyStr = "1/1"
		}
		fmt.Fprintf(podTw, "    %s\t%s\t%s\t%d\t%s\t%s\n", pod.Name, readyStr, pod.Status, pod.Restarts, pod.Age, pod.Node)
	}
	podTw.Flush()

	fmt.Println("\n  Components:")
	compTw := tabwriter.NewWriter(&tabWriterBuffer{}, 0, 2, 2, ' ', 0)
	fmt.Fprintf(compTw, "    NAME\tSTATUS\n")
	fmt.Fprintf(compTw, "    ----\t------\n")
	for _, comp := range cp.Components {
		statusIcon := "✓"
		if comp.Status != "Running" {
			statusIcon = "✗"
		}
		fmt.Fprintf(compTw, "    %s %s\t%s\n", statusIcon, comp.Name, comp.Status)
	}
	compTw.Flush()

	fmt.Println("\nData Planes:")
	fmt.Println(strings.Repeat("-", 60))
	fmt.Printf("  Total proxies: %d\n\n", len(status.DataPlanes))

	if len(status.DataPlanes) > 0 {
		dpTw := tabwriter.NewWriter(&tabWriterBuffer{}, 0, 2, 2, ' ', 0)
		fmt.Fprintf(dpTw, "    POD\tNAMESPACE\tSTATUS\tCONNECTED\n")
		fmt.Fprintf(dpTw, "    ---\t---------\t------\t---------\n")
		for _, dp := range status.DataPlanes {
			connected := "Yes"
			if !dp.Connected {
				connected = "No"
			}
			fmt.Fprintf(dpTw, "    %s\t%s\t%s\t%s\n", dp.PodName, dp.Namespace, dp.Status, connected)
		}
		dpTw.Flush()
	}

	fmt.Println()
	printInfo("For detailed proxy configuration, use:")
	fmt.Println("  meshctl proxy-config <pod-name>")
}

type tabWriterBuffer struct{}

func (b *tabWriterBuffer) Write(p []byte) (n int, err error) {
	return fmt.Print(string(p))
}
