package configapi

import (
	"context"
	"fmt"
	"strings"
	"text/tabwriter"
)

func (c *Client) TrafficShift(ctx context.Context, req *TrafficShiftRequest) (*TrafficShiftResponse, error) {
	if err := validateTrafficShiftRequest(req); err != nil {
		return nil, err
	}

	policy, err := c.GetTrafficPolicy(ctx, req.ServiceName, req.Namespace)
	if err != nil {
		if !strings.Contains(err.Error(), "404") && !strings.Contains(err.Error(), "not found") {
			return nil, err
		}
		policy = &TrafficPolicy{
			ServiceName: req.ServiceName,
			Namespace:   req.Namespace,
		}
	}

	previousWeights := getCurrentWeights(policy, req.FromVersion, req.ToVersion)

	updatedPolicy, err := applyTrafficShift(policy, req)
	if err != nil {
		return nil, err
	}

	if err := c.UpdateTrafficPolicy(ctx, req.ServiceName, req.Namespace, updatedPolicy); err != nil {
		return nil, fmt.Errorf("failed to update traffic policy: %w", err)
	}

	newWeights := getCurrentWeights(updatedPolicy, req.FromVersion, req.ToVersion)

	return &TrafficShiftResponse{
		Success:         true,
		Message:         fmt.Sprintf("Traffic shifted successfully: %d%% from %s to %s", req.Weight, req.FromVersion, req.ToVersion),
		Policy:          *updatedPolicy,
		PreviousWeights: previousWeights,
		NewWeights:      newWeights,
	}, nil
}

func (c *Client) RollbackTraffic(ctx context.Context, serviceName, namespace string) (*TrafficShiftResponse, error) {
	policy, err := c.GetTrafficPolicy(ctx, serviceName, namespace)
	if err != nil {
		return nil, err
	}

	if len(policy.Rules) == 0 {
		return nil, fmt.Errorf("no traffic policy found for service %s/%s", namespace, serviceName)
	}

	versions := make(map[string]bool)
	for _, rule := range policy.Rules {
		for _, dest := range rule.Destinations {
			versions[dest.Version] = true
		}
	}

	if len(versions) < 2 {
		return nil, fmt.Errorf("only one version found, nothing to rollback")
	}

	var versionList []string
	for v := range versions {
		versionList = append(versionList, v)
	}

	req := &TrafficShiftRequest{
		ServiceName: serviceName,
		Namespace:   namespace,
		FromVersion: versionList[1],
		ToVersion:   versionList[0],
		Weight:      100,
	}

	return c.TrafficShift(ctx, req)
}

func validateTrafficShiftRequest(req *TrafficShiftRequest) error {
	if req.ServiceName == "" {
		return fmt.Errorf("service name is required")
	}
	if req.Namespace == "" {
		return fmt.Errorf("namespace is required")
	}
	if req.FromVersion == "" {
		return fmt.Errorf("from version is required")
	}
	if req.ToVersion == "" {
		return fmt.Errorf("to version is required")
	}
	if req.Weight < 0 || req.Weight > 100 {
		return fmt.Errorf("weight must be between 0 and 100")
	}
	if req.FromVersion == req.ToVersion {
		return fmt.Errorf("from and to versions must be different")
	}
	return nil
}

func applyTrafficShift(policy *TrafficPolicy, req *TrafficShiftRequest) (*TrafficPolicy, error) {
	var targetRule *TrafficRule
	for i := range policy.Rules {
		if req.Match == nil {
			if len(policy.Rules[i].Destinations) > 0 {
				targetRule = &policy.Rules[i]
				break
			}
		} else if matchesRule(&policy.Rules[i], req.Match) {
			targetRule = &policy.Rules[i]
			break
		}
	}

	if targetRule == nil {
		targetRule = &TrafficRule{
			Name:         fmt.Sprintf("route-%s-to-%s", req.FromVersion, req.ToVersion),
			Destinations: []TrafficDestination{},
			Match:        req.Match,
		}
		policy.Rules = append(policy.Rules, *targetRule)
		targetRule = &policy.Rules[len(policy.Rules)-1]
	}

	fromDest := findOrCreateDestination(targetRule, req.FromVersion)
	toDest := findOrCreateDestination(targetRule, req.ToVersion)

	if fromDest.Weight-req.Weight < 0 {
		return nil, fmt.Errorf("insufficient weight on version %s (current: %d, requested shift: %d)", req.FromVersion, fromDest.Weight, req.Weight)
	}

	fromDest.Weight -= req.Weight
	toDest.Weight += req.Weight

	normalizeWeights(targetRule)

	return policy, nil
}

func findOrCreateDestination(rule *TrafficRule, version string) *TrafficDestination {
	for i := range rule.Destinations {
		if rule.Destinations[i].Version == version {
			return &rule.Destinations[i]
		}
	}

	dest := TrafficDestination{
		Version: version,
		Weight:  100,
		Host:    fmt.Sprintf("%s-%s", rule.Name, version),
	}
	rule.Destinations = append(rule.Destinations, dest)
	return &rule.Destinations[len(rule.Destinations)-1]
}

func normalizeWeights(rule *TrafficRule) {
	total := 0
	for _, dest := range rule.Destinations {
		total += dest.Weight
	}

	if total == 0 {
		return
	}

	if total != 100 {
		scale := float64(100) / float64(total)
		for i := range rule.Destinations {
			rule.Destinations[i].Weight = int(float64(rule.Destinations[i].Weight) * scale)
		}

		rule.Destinations[0].Weight += 100 - sumWeights(rule.Destinations)
	}
}

func sumWeights(dests []TrafficDestination) int {
	sum := 0
	for _, d := range dests {
		sum += d.Weight
	}
	return sum
}

func matchesRule(rule *TrafficRule, match *TrafficMatch) bool {
	if rule.Match == nil {
		return false
	}

	if match.Prefix != "" && rule.Match.Prefix != match.Prefix {
		return false
	}
	if match.Method != "" && rule.Match.Method != match.Method {
		return false
	}

	for k, v := range match.Headers {
		if rule.Match.Headers == nil || rule.Match.Headers[k] != v {
			return false
		}
	}

	return true
}

func getCurrentWeights(policy *TrafficPolicy, fromVersion, toVersion string) []VersionWeight {
	weights := []VersionWeight{}

	if len(policy.Rules) == 0 {
		return weights
	}

	seen := make(map[string]bool)
	for _, rule := range policy.Rules {
		for _, dest := range rule.Destinations {
			if !seen[dest.Version] {
				seen[dest.Version] = true
				weights = append(weights, VersionWeight{
					Version: dest.Version,
					Weight:  dest.Weight,
				})
			}
		}
	}

	return weights
}

func FormatTrafficPolicyTable(policy *TrafficPolicy) string {
	var sb strings.Builder
	tw := tabwriter.NewWriter(&sb, 0, 2, 2, ' ', 0)

	fmt.Fprintf(tw, "SERVICE\tNAMESPACE\tUPDATED AT\n")
	fmt.Fprintf(tw, "-------\t---------\t----------\n")
	fmt.Fprintf(tw, "%s\t%s\t%s\n", policy.ServiceName, policy.Namespace, policy.UpdatedAt.Format("2006-01-02 15:04:05"))
	tw.Flush()

	sb.WriteString("\nTraffic Rules:\n")
	sb.WriteString(strings.Repeat("-", 80) + "\n")

	for i, rule := range policy.Rules {
		fmt.Fprintf(&sb, "\nRule %d: %s\n", i+1, rule.Name)
		if rule.Match != nil {
			fmt.Fprintf(&sb, "  Match:\n")
			if rule.Match.Prefix != "" {
				fmt.Fprintf(&sb, "    Prefix: %s\n", rule.Match.Prefix)
			}
			if rule.Match.Method != "" {
				fmt.Fprintf(&sb, "    Method: %s\n", rule.Match.Method)
			}
			if len(rule.Match.Headers) > 0 {
				fmt.Fprintf(&sb, "    Headers:\n")
				for k, v := range rule.Match.Headers {
					fmt.Fprintf(&sb, "      %s: %s\n", k, v)
				}
			}
		}

		sb.WriteString("\n")
		destTw := tabwriter.NewWriter(&sb, 0, 2, 2, ' ', 0)
		fmt.Fprintf(destTw, "  VERSION\tWEIGHT\tHOST\n")
		fmt.Fprintf(destTw, "  -------\t------\t----\n")

		for _, dest := range rule.Destinations {
			host := dest.Host
			if host == "" {
				host = "-"
			}
			fmt.Fprintf(destTw, "  %s\t%d%%\t%s\n", dest.Version, dest.Weight, host)
		}
		destTw.Flush()
	}

	return sb.String()
}

func FormatTrafficShiftResponse(resp *TrafficShiftResponse) string {
	var sb strings.Builder

	sb.WriteString("Traffic Shift Result:\n")
	sb.WriteString(strings.Repeat("=", 50) + "\n")
	sb.WriteString(fmt.Sprintf("Service: %s/%s\n", resp.Policy.Namespace, resp.Policy.ServiceName))
	sb.WriteString(fmt.Sprintf("Status: %s\n", resp.Message))
	sb.WriteString("\n")

	sb.WriteString("Weight Changes:\n")
	sb.WriteString(strings.Repeat("-", 50) + "\n")

	prevWeights := make(map[string]int)
	for _, w := range resp.PreviousWeights {
		prevWeights[w.Version] = w.Weight
	}

	for _, newW := range resp.NewWeights {
		prev := prevWeights[newW.Version]
		diff := newW.Weight - prev
		diffStr := ""
		if diff > 0 {
			diffStr = fmt.Sprintf(" (+%d)", diff)
		} else if diff < 0 {
			diffStr = fmt.Sprintf(" (%d)", diff)
		}
		sb.WriteString(fmt.Sprintf("  %s: %d%% -> %d%%%s\n", newW.Version, prev, newW.Weight, diffStr))
	}

	return sb.String()
}

func FormatVersionWeights(weights []VersionWeight) string {
	var sb strings.Builder
	tw := tabwriter.NewWriter(&sb, 0, 2, 2, ' ', 0)

	fmt.Fprintf(tw, "VERSION\tWEIGHT\n")
	fmt.Fprintf(tw, "-------\t------\n")

	for _, w := range weights {
		fmt.Fprintf(tw, "%s\t%d%%\n", w.Version, w.Weight)
	}

	tw.Flush()
	return sb.String()
}
