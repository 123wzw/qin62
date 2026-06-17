package cmd

import (
	"context"
	"fmt"
	"time"

	"github.com/lightmesh/lightmesh/cmd/meshctl/pkg/k8s"
	"github.com/lightmesh/lightmesh/cmd/meshctl/pkg/xdsclient"
	"github.com/spf13/cobra"
)

var (
	configTypeStr string
	adminPort     int
	summary       bool
)

func NewProxyConfigCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "proxy-config <pod-name>",
		Short: "View proxy configuration for a sidecar",
		Long: `Retrieve and display the xDS configuration from an Envoy sidecar proxy.

This command port-forwards to the pod's admin port and fetches the configuration
dump. You can filter by configuration type (LDS, RDS, CDS, EDS) or view all.

Available config types:
  lds - Listener Discovery Service (listeners)
  rds - Route Discovery Service (routes)
  cds - Cluster Discovery Service (clusters)
  eds - Endpoint Discovery Service (endpoints)
  all - All configuration types`,
		Example: `  # View all config for a pod
  meshctl proxy-config my-pod

  # View listeners only
  meshctl proxy-config my-pod --type lds

  # View clusters in JSON format
  meshctl proxy-config my-pod --type cds --output json

  # View routes in specific namespace
  meshctl proxy-config my-pod --type rds --namespace default

  # Show summary only
  meshctl proxy-config my-pod --summary`,
		Args: cobra.ExactArgs(1),
		RunE: runProxyConfig,
	}

	cmd.Flags().StringVar(&configTypeStr, "type", "all", "Configuration type (lds|rds|cds|eds|all)")
	cmd.Flags().IntVar(&adminPort, "admin-port", 15000, "Envoy admin port")
	cmd.Flags().BoolVar(&summary, "summary", false, "Show summary only")

	return cmd
}

func runProxyConfig(cmd *cobra.Command, args []string) error {
	podName := args[0]

	configType, err := xdsclient.ParseConfigType(configTypeStr)
	if err != nil {
		return err
	}

	printInfo(fmt.Sprintf("Fetching %s config for pod %s/%s", configType, namespace, podName))
	fmt.Println()

	client, err := k8s.NewClient(kubeconfig)
	if err != nil {
		return fmt.Errorf("failed to create k8s client: %w", err)
	}

	xdsClient := xdsclient.NewClient(client.Clientset(), client.Config(), namespace)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	dump, err := xdsClient.GetConfigDump(ctx, podName, configType, adminPort)
	if err != nil {
		return fmt.Errorf("failed to get config dump: %w\n\nHint: Make sure the pod has an Envoy sidecar with admin port %d exposed.", err, adminPort)
	}

	printSuccess("Configuration retrieved successfully")
	fmt.Println()

	if summary {
		summaryText, err := xdsclient.FormatSummary(dump)
		if err != nil {
			return fmt.Errorf("failed to format summary: %w", err)
		}
		fmt.Println(summaryText)
		return nil
	}

	formatter, err := xdsclient.GetFormatter(outputFormat)
	if err != nil {
		return err
	}

	output, err := formatter(dump)
	if err != nil {
		return fmt.Errorf("failed to format output: %w", err)
	}

	fmt.Println(output)

	if outputFormat == "table" {
		if configType == xdsclient.ConfigTypeLDS || configType == xdsclient.ConfigTypeAll {
			listeners, err := xdsclient.ParseListeners(dump.Data)
			if err == nil && len(listeners) > 0 {
				fmt.Println()
				fmt.Println("Listeners Detail:")
				fmt.Println(xdsclient.FormatListenersTable(listeners))
			}
		}

		if configType == xdsclient.ConfigTypeCDS || configType == xdsclient.ConfigTypeAll {
			clusters, err := xdsclient.ParseClusters(dump.Data)
			if err == nil && len(clusters) > 0 {
				fmt.Println()
				fmt.Println("Clusters Detail:")
				fmt.Println(xdsclient.FormatClustersTable(clusters))
			}
		}
	}

	return nil
}
