package xds

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/lightmesh/lightmesh/pkg/common/types"
	"github.com/lightmesh/lightmesh/pkg/config"
)

func (c *GRPCClient) SubscribeClusters(nodeID string) error {
	c.logger.Info("Subscribing to CDS")

	ctx, cancel := context.WithCancel(context.Background())

	c.mu.Lock()
	c.streams["cds"] = &streamInfo{
		cancel: cancel,
		subs:   nil,
	}
	c.mu.Unlock()

	ctx = c.createOutgoingContext(ctx)
	c.registerCancel("cds", cancel)

	go func() {
		for {
			select {
			case <-ctx.Done():
				c.logger.Info("CDS subscription stopped")
				return
			default:
				if err := c.streamClusters(ctx, nodeID); err != nil {
					if ctx.Err() != nil {
						return
					}
					c.handleStreamDisconnect("CDS", err)
					backoffDuration := c.reconnectBackoff.NextBackOff()
					c.logger.Errorf("CDS stream error, reconnecting in %v: %v", backoffDuration, err)
					time.Sleep(backoffDuration)
				}
			}
		}
	}()

	return nil
}

func (c *GRPCClient) streamClusters(ctx context.Context, nodeID string) error {
	c.logger.Debug("Starting CDS stream")

	req := &DiscoveryRequest{
		Node: &Node{
			Id:      nodeID,
			Cluster: c.cluster,
		},
		TypeUrl: "type.googleapis.com/envoy.config.cluster.v3.Cluster",
	}

	stream, err := c.sendDiscoveryRequest(ctx, req)
	if err != nil {
		return fmt.Errorf("failed to send CDS request: %w", err)
	}

	for {
		resp, err := stream.Recv()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("CDS stream error: %w", err)
		}

		clusters, err := c.parseClusters(resp)
		if err != nil {
			c.logger.Errorf("Failed to parse CDS response: %v", err)
			continue
		}

		c.cache.UpdateClusters(clusters)
		c.logger.Infof("Received %d clusters from CDS", len(clusters))

		ack := &DiscoveryRequest{
			Node:          req.Node,
			TypeUrl:       req.TypeUrl,
			VersionInfo:   resp.VersionInfo,
			ResponseNonce: resp.Nonce,
		}
		if err := stream.Send(ack); err != nil {
			c.logger.Errorf("Failed to send CDS ACK: %v", err)
		}
	}
}

func (c *GRPCClient) parseClusters(resp *DiscoveryResponse) ([]config.Cluster, error) {
	clusters := make([]config.Cluster, 0, len(resp.Resources))

	for _, res := range resp.Resources {
		cluster, err := c.parseClusterResource(res)
		if err != nil {
			return nil, fmt.Errorf("failed to parse cluster resource: %w", err)
		}
		clusters = append(clusters, cluster)
	}

	return clusters, nil
}

func (c *GRPCClient) parseClusterResource(res *Resource) (config.Cluster, error) {
	if res == nil {
		return config.Cluster{}, fmt.Errorf("nil resource")
	}

	cluster := config.Cluster{
		Name:        res.Name,
		ServiceName: res.ServiceName,
		Namespace:   res.Namespace,
		LbPolicy:    res.LbPolicy,
	}

	if len(res.Endpoints) > 0 {
		cluster.Endpoints = make([]types.Endpoint, 0, len(res.Endpoints))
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
			cluster.Endpoints = append(cluster.Endpoints, endpoint)
		}
	}

	return cluster, nil
}
