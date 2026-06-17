package main

import (
	"fmt"
	"os"

	"github.com/lightmesh/lightmesh/pkg/proxy/bootstrap"
	"github.com/spf13/cobra"
)

var (
	configPath       string
	nodeID           string
	controlPlaneAddr string
	metricsAddr      string
	logLevel         string
)

var rootCmd = &cobra.Command{
	Use:   "dataplane",
	Short: "LightMesh Data Plane Sidecar Proxy",
	Long: `LightMesh Data Plane is a high-performance sidecar proxy that handles
service-to-service communication, traffic management, and observability.`,
	Run: func(cmd *cobra.Command, args []string) {
		runProxy()
	},
}

var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "Print the version information",
	Run: func(cmd *cobra.Command, args []string) {
		fmt.Println("LightMesh Data Plane v1.0.0")
	},
}

func init() {
	rootCmd.PersistentFlags().StringVarP(&configPath, "config", "c", "", "Path to configuration file")
	rootCmd.PersistentFlags().StringVarP(&nodeID, "node-id", "n", "dataplane-1", "Node ID for this proxy instance")
	rootCmd.PersistentFlags().StringVarP(&controlPlaneAddr, "control-plane", "x", "localhost:15010", "Control plane address")
	rootCmd.PersistentFlags().StringVarP(&metricsAddr, "metrics-addr", "m", ":9090", "Metrics and admin server address")
	rootCmd.PersistentFlags().StringVarP(&logLevel, "log-level", "l", "info", "Log level (debug, info, warn, error)")

	rootCmd.AddCommand(versionCmd)
}

func runProxy() {
	if nodeID == "" {
		hostname, err := os.Hostname()
		if err == nil {
			nodeID = hostname
		} else {
			nodeID = "dataplane-sidecar"
		}
	}

	cfg := bootstrap.BootstrapConfig{
		ConfigPath:       configPath,
		NodeID:           nodeID,
		ControlPlaneAddr: controlPlaneAddr,
		MetricsAddr:      metricsAddr,
		LogLevel:         logLevel,
	}

	b, err := bootstrap.NewBootstrap(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to create bootstrap: %v\n", err)
		os.Exit(1)
	}

	if err := b.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "Proxy exited with error: %v\n", err)
		os.Exit(1)
	}
}

func main() {
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}
