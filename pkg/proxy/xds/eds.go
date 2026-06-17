package xds

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/lightmesh/lightmesh/pkg/common/types"
)

func (c *GRPCClient) SubscribeEndpoints(nodeID string, clusterNames []string) error {
	c.logger.Infof("Subscribing to EDS for clusters: %v", clusterNames)

	ctx, cancel := context.WithCancel(context.Background())

	subsCopy := make([]string, len(clusterNames))
	copy(subsCopy, clusterNames)

	c.mu.Lock()
	c.streams["eds"] = &streamInfo{
		cancel: cancel,
		subs:   subsCopy,
	}
	c.mu.Unlock()

	ctx = c.createOutgoingContext(ctx)
	c.registerCancel("eds", cancel)

	go func() {
		for {
			select {
			case <-ctx.Done():
				c.logger.Info("EDS subscription stopped")
				return
			default:
				if err := c.streamEndpoints(ctx, nodeID, clusterNames); err != nil {
					if ctx.Err() != nil {
						return
					}
					c.handleStreamDisconnect("EDS", err)
					backoffDuration := c.reconnectBackoff.NextBackOff()
					c.logger.Errorf("EDS stream error, reconnecting in %v: %v", backoffDuration, err)
					time.Sleep(backoffDuration)
				}
			}
		}
	}()

	return nil
}

func (c *GRPCClient) streamEndpoints(ctx context.Context, nodeID string, clusterNames []string) error {
	c.logger.Debug("Starting EDS stream")

	req := &DiscoveryRequest{
		Node: &Node{
			Id:      nodeID,
			Cluster: c.cluster,
		},
		TypeUrl:       "type.googleapis.com/envoy.config.endpoint.v3.ClusterLoadAssignment",
		ResourceNames: clusterNames,
	}

	stream, err := c.sendDiscoveryRequest(ctx, req)
	if err != nil {
		return fmt.Errorf("failed to send EDS request: %w", err)
	}

	for {
		resp, err := stream.Recv()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("EDS stream error: %w", err)
		}

		endpointsMap, err := c.parseEndpoints(resp)
		if err != nil {
			c.logger.Errorf("Failed to parse EDS response: %v", err)
			continue
		}

		for clusterName, endpoints := range endpointsMap {
			c.cache.UpdateEndpoints(clusterName, endpoints)
			c.logger.Infof("Received %d endpoints for cluster %s from EDS", len(endpoints), clusterName)
		}

		ack := &DiscoveryRequest{
			Node:          req.Node,
			TypeUrl:       req.TypeUrl,
			VersionInfo:   resp.VersionInfo,
			ResponseNonce: resp.Nonce,
			ResourceNames: clusterNames,
		}
		if err := stream.Send(ack); err != nil {
			c.logger.Errorf("Failed to send EDS ACK: %v", err)
		}
	}
}

func (c *GRPCClient) parseEndpoints(resp *DiscoveryResponse) (map[string][]types.Endpoint, error) {
	endpointsMap := make(map[string][]types.Endpoint)

	for _, res := range resp.Resources {
		clusterName, endpoints, err := c.parseEndpointResource(res)
		if err != nil {
			return nil, fmt.Errorf("failed to parse endpoint resource: %w", err)
		}
		endpointsMap[clusterName] = endpoints
	}

	return endpointsMap, nil
}

func (c *GRPCClient) parseEndpointResource(res *Resource) (string, []types.Endpoint, error) {
	if res == nil {
		return "", nil, fmt.Errorf("nil resource")
	}

	clusterName := res.Name
	endpoints := make([]types.Endpoint, 0, len(res.Endpoints))

	for _, ep := range res.Endpoints {
		endpoint := types.Endpoint{
			Address: ep.Address,
			Port:    ep.Port,
			Weight:  ep.Weight,
			Labels:  ep.Labels,
		}
		switch ep.HealthStatus {
		case "HEALTHY":
			endpoint.HealthStatus = types.HealthStatusHealthy
		case "UNHEALTHY":
			endpoint.HealthStatus = types.HealthStatusUnhealthy
		case "DEGRADED":
			endpoint.HealthStatus = types.HealthStatusDegraded
		default:
			endpoint.HealthStatus = types.HealthStatusUnknown
		}
		endpoints = append(endpoints, endpoint)
	}

	return clusterName, endpoints, nil
}
