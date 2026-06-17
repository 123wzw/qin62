package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/lightmesh/lightmesh/cmd/meshctl/pkg/configapi"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

var (
	fromVersion string
	toVersion   string
	weight      int
	apiEndpoint string
	apiKey      string
	rollback    bool
	headerMatch []string
)

func NewTrafficShiftCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "traffic-shift <service-name>",
		Short: "Dynamically adjust traffic routing weights",
		Long: `Adjust traffic routing weights between different versions of a service.

This command allows you to gradually shift traffic from one version of a service
to another. It supports:
- Gradual traffic shifting (canary releases)
- Full version cutover
- Rollback to previous version
- Header-based routing for A/B testing

The weight parameter specifies the percentage of traffic to shift from the
source version to the target version. For example, --weight 10 will shift
10% of traffic from v1 to v2.`,
		Example: `  # Shift 5% traffic from v1 to v2
  meshctl traffic-shift my-service --from v1 --to v2 --weight 5

  # Gradually increase to 50%
  meshctl traffic-shift my-service --from v1 --to v2 --weight 50

  # Full cutover to v2
  meshctl traffic-shift my-service --from v1 --to v2 --weight 100

  # Rollback to v1
  meshctl traffic-shift my-service --rollback

  # Shift traffic with header matching (A/B testing)
  meshctl traffic-shift my-service --from v1 --to v2 --weight 100 \
    --header-match "x-user-type=beta"

  # Specify custom control plane API endpoint
  meshctl traffic-shift my-service --from v1 --to v2 --weight 10 \
    --api-endpoint http://control-plane:8080

  # View current traffic policy
  meshctl traffic-shift my-service --view`,
		Args: cobra.ExactArgs(1),
		RunE: runTrafficShift,
	}

	cmd.Flags().StringVar(&fromVersion, "from", "", "Source version to shift traffic from")
	cmd.Flags().StringVar(&toVersion, "to", "", "Target version to shift traffic to")
	cmd.Flags().IntVar(&weight, "weight", 0, "Percentage of traffic to shift (0-100)")
	cmd.Flags().StringVar(&apiEndpoint, "api-endpoint", "http://lightmesh-control-plane.lightmesh-system:8080", "Control plane API endpoint")
	cmd.Flags().StringVar(&apiKey, "api-key", "", "API key for authentication")
	cmd.Flags().BoolVar(&rollback, "rollback", false, "Rollback all traffic to the original version")
	cmd.Flags().StringArrayVar(&headerMatch, "header-match", nil, "Header match rules for traffic shifting (key=value)")
	cmd.Flags().Bool("view", false, "View current traffic policy without making changes")

	return cmd
}

func runTrafficShift(cmd *cobra.Command, args []string) error {
	serviceName := args[0]
	view, _ := cmd.Flags().GetBool("view")

	if view {
		return viewTrafficPolicy(serviceName)
	}

	if rollback {
		return rollbackTraffic(serviceName)
	}

	if fromVersion == "" || toVersion == "" || weight == 0 {
		return fmt.Errorf("--from, --to, and --weight are required unless using --rollback or --view")
	}

	printInfo(fmt.Sprintf("Shifting %d%% traffic from %s to %s for service %s/%s", weight, fromVersion, toVersion, namespace, serviceName))
	fmt.Println()

	client := configapi.NewClient(apiEndpoint,
		configapi.WithAPIKey(apiKey),
		configapi.WithTimeout(30*time.Second),
	)

	req := &configapi.TrafficShiftRequest{
		ServiceName: serviceName,
		Namespace:   namespace,
		FromVersion: fromVersion,
		ToVersion:   toVersion,
		Weight:      weight,
	}

	if len(headerMatch) > 0 {
		match := &configapi.TrafficMatch{
			Headers: make(map[string]string),
		}
		for _, h := range headerMatch {
			parts := strings.SplitN(h, "=", 2)
			if len(parts) == 2 {
				match.Headers[parts[0]] = parts[1]
			}
		}
		req.Match = match
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	resp, err := client.TrafficShift(ctx, req)
	if err != nil {
		return fmt.Errorf("traffic shift failed: %w", err)
	}

	printSuccess("Traffic shift completed successfully")
	fmt.Println()

	if outputFormat == "json" {
		data, _ := json.MarshalIndent(resp, "", "  ")
		fmt.Println(string(data))
	} else if outputFormat == "yaml" {
		data, _ := yaml.Marshal(resp)
		fmt.Println(string(data))
	} else {
		fmt.Println(configapi.FormatTrafficShiftResponse(resp))
		fmt.Println()
		printInfo("To verify the change, run:")
		fmt.Printf("  meshctl traffic-shift %s --view --namespace %s\n", serviceName, namespace)
	}

	return nil
}

func viewTrafficPolicy(serviceName string) error {
	printInfo(fmt.Sprintf("Viewing traffic policy for %s/%s", namespace, serviceName))
	fmt.Println()

	client := configapi.NewClient(apiEndpoint,
		configapi.WithAPIKey(apiKey),
		configapi.WithTimeout(30*time.Second),
	)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	policy, err := client.GetTrafficPolicy(ctx, serviceName, namespace)
	if err != nil {
		return fmt.Errorf("failed to get traffic policy: %w", err)
	}

	if outputFormat == "json" {
		data, _ := json.MarshalIndent(policy, "", "  ")
		fmt.Println(string(data))
	} else if outputFormat == "yaml" {
		data, _ := yaml.Marshal(policy)
		fmt.Println(string(data))
	} else {
		fmt.Println(configapi.FormatTrafficPolicyTable(policy))
	}

	return nil
}

func rollbackTraffic(serviceName string) error {
	printInfo(fmt.Sprintf("Rolling back traffic for service %s/%s", namespace, serviceName))
	fmt.Println()

	client := configapi.NewClient(apiEndpoint,
		configapi.WithAPIKey(apiKey),
		configapi.WithTimeout(30*time.Second),
	)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	resp, err := client.RollbackTraffic(ctx, serviceName, namespace)
	if err != nil {
		return fmt.Errorf("rollback failed: %w", err)
	}

	printSuccess("Rollback completed successfully")
	fmt.Println()

	if outputFormat == "json" {
		data, _ := json.MarshalIndent(resp, "", "  ")
		fmt.Println(string(data))
	} else if outputFormat == "yaml" {
		data, _ := yaml.Marshal(resp)
		fmt.Println(string(data))
	} else {
		fmt.Println(configapi.FormatTrafficShiftResponse(resp))
	}

	return nil
}
