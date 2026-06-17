package cmd

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/lightmesh/lightmesh/cmd/meshctl/pkg/k8s"
	"github.com/lightmesh/lightmesh/pkg/observability/logs"
	"github.com/lightmesh/lightmesh/pkg/observability/logs/sources"
	"github.com/spf13/cobra"
)

var (
	logSource      string
	logLevel       string
	traceID        string
	grepKeyword    string
	sinceDuration  string
	tailLines      int
	followLogs     bool
	includeTrace   bool
	jaegerURL      string
	consulAddr     string
	proxyAdminPort int
)

func NewLogsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "logs [service-name]",
		Short: "View and aggregate logs from multiple sources",
		Long: `View and aggregate logs from multiple sources including application logs,
proxy logs, and distributed traces.

This command combines logs from:
- Application containers (app source)
- Sidecar proxies (proxy source)
- Distributed tracing systems (trace source)

Logs are merged and sorted by timestamp for a unified view.`,
		Example: `  # View logs for a service (all sources)
  meshctl logs my-service

  # View only proxy logs
  meshctl logs my-service --source proxy

  # View error logs only
  meshctl logs my-service --level error

  # Filter by trace ID
  meshctl logs my-service --trace-id abc123def456

  # Search for keyword in logs
  meshctl logs my-service --grep "error"

  # View logs from last 30 minutes
  meshctl logs my-service --since 30m

  # View last 100 lines
  meshctl logs my-service --tail 100

  # Follow logs in real-time
  meshctl logs my-service -f

  # Output in JSON format
  meshctl logs my-service --output json

  # Include trace data in logs
  meshctl logs my-service --include-trace`,
		Args: cobra.ExactArgs(1),
		RunE: runLogs,
	}

	cmd.Flags().StringVarP(&logSource, "source", "", "all", "Log source (proxy|app|all)")
	cmd.Flags().StringVarP(&logLevel, "level", "", "", "Log level filter (debug|info|warn|error)")
	cmd.Flags().StringVar(&traceID, "trace-id", "", "Filter by trace ID")
	cmd.Flags().StringVar(&grepKeyword, "grep", "", "Keyword filter")
	cmd.Flags().StringVar(&sinceDuration, "since", "", "Show logs since duration (e.g., 1h, 30m)")
	cmd.Flags().IntVar(&tailLines, "tail", 100, "Number of lines to show from the end")
	cmd.Flags().BoolVarP(&followLogs, "follow", "f", false, "Follow log output in real-time")
	cmd.Flags().BoolVar(&includeTrace, "include-trace", false, "Include trace data in logs")
	cmd.Flags().StringVar(&jaegerURL, "jaeger-url", "", "Jaeger API endpoint URL")
	cmd.Flags().StringVar(&consulAddr, "consul-addr", "", "Consul address (for non-K8s environments)")
	cmd.Flags().IntVar(&proxyAdminPort, "proxy-admin-port", 9901, "Proxy admin port")

	return cmd
}

func runLogs(cmd *cobra.Command, args []string) error {
	serviceName := args[0]

	aggregator := logs.NewAggregator()

	k8sClient, err := k8s.NewClient(kubeconfig)
	useK8s := err == nil

	if useK8s {
		if logSource == "all" || logSource == "app" {
			appSource := sources.NewK8sPodSource(k8sClient.Clientset(), "", logs.SourceApp)
			aggregator.AddSource(appSource)
		}
		if logSource == "all" || logSource == "proxy" {
			proxySource := sources.NewK8sPodSource(k8sClient.Clientset(), "envoy", logs.SourceProxy)
			aggregator.AddSource(proxySource)
		}
	} else {
		if logSource == "all" || logSource == "proxy" {
			proxySource := sources.NewProxyAdminSource(
				fmt.Sprintf("localhost:%d", proxyAdminPort),
				serviceName,
				namespace,
			)
			aggregator.AddSource(proxySource)
		}
		if consulAddr != "" {
			if logSource == "all" || logSource == "app" {
				consulSource, err := sources.NewConsulSource(consulAddr, serviceName, namespace)
				if err == nil {
					aggregator.AddSource(consulSource)
				}
			}
		}
	}

	if includeTrace && jaegerURL != "" {
		jaegerSource := sources.NewJaegerSource(jaegerURL, serviceName, namespace)
		aggregator.AddSource(jaegerSource)
	}

	if len(aggregator.Sources()) == 0 {
		return fmt.Errorf("no log sources available. Please configure K8s or non-K8s environment")
	}

	fetchOpts := sources.FetchOptions{
		Service:   serviceName,
		Namespace: namespace,
		Since:     sinceDuration,
		Tail:      tailLines,
		Follow:    followLogs,
	}

	filter := logs.NewFilter()
	if logLevel != "" {
		filter.WithLevel(logs.LogLevel(logLevel))
	}
	if traceID != "" {
		filter.WithTraceID(traceID)
	}
	if grepKeyword != "" {
		filter.WithKeyword(grepKeyword)
	}
	if serviceName != "" {
		filter.WithService(serviceName)
	}
	if sinceDuration != "" {
		if d, err := time.ParseDuration(sinceDuration); err == nil {
			filter.WithSince(time.Now().Add(-d))
		}
	}

	formatter := logs.NewFormatter(outputFormat)

	if followLogs {
		return streamLogs(aggregator, fetchOpts, filter, formatter)
	}

	return fetchAndPrintLogs(aggregator, fetchOpts, filter, formatter)
}

func fetchAndPrintLogs(aggregator *logs.Aggregator, opts sources.FetchOptions, filter *logs.Filter, formatter logs.Formatter) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	entries, err := aggregator.Fetch(ctx, opts)
	if err != nil {
		return fmt.Errorf("failed to fetch logs: %w", err)
	}

	filtered := filter.Apply(entries)

	if len(filtered) == 0 {
		printInfo("No logs found matching the criteria")
		return nil
	}

	fmt.Print(formatter.FormatAll(filtered))
	printInfo(fmt.Sprintf("Showing %d log entries", len(filtered)))

	return nil
}

func streamLogs(aggregator *logs.Aggregator, opts sources.FetchOptions, filter *logs.Filter, formatter logs.Formatter) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		<-sigCh
		cancel()
	}()

	stream, err := aggregator.Stream(ctx, opts)
	if err != nil {
		return fmt.Errorf("failed to start log stream: %w", err)
	}

	filteredStream := filter.FilterStream(stream)

	printInfo(fmt.Sprintf("Following logs... (Ctrl+C to exit)"))
	fmt.Println()

	for entry := range filteredStream {
		fmt.Println(formatter.Format(entry))
	}

	return nil
}
