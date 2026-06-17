package xds

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/lightmesh/lightmesh/pkg/common/types"
	"github.com/lightmesh/lightmesh/pkg/config"
)

func (c *GRPCClient) SubscribeListeners(nodeID string) error {
	c.logger.Info("Subscribing to LDS")

	ctx, cancel := context.WithCancel(context.Background())

	c.mu.Lock()
	c.streams["lds"] = &streamInfo{
		cancel: cancel,
		subs:   nil,
	}
	c.mu.Unlock()

	ctx = c.createOutgoingContext(ctx)
	c.registerCancel("lds", cancel)

	go func() {
		for {
			select {
			case <-ctx.Done():
				c.logger.Info("LDS subscription stopped")
				return
			default:
				if err := c.streamListeners(ctx, nodeID); err != nil {
					if ctx.Err() != nil {
						return
					}
					c.handleStreamDisconnect("LDS", err)
					backoffDuration := c.reconnectBackoff.NextBackOff()
					c.logger.Errorf("LDS stream error, reconnecting in %v: %v", backoffDuration, err)
					time.Sleep(backoffDuration)
				}
			}
		}
	}()

	return nil
}

func (c *GRPCClient) streamListeners(ctx context.Context, nodeID string) error {
	c.logger.Debug("Starting LDS stream")

	req := &DiscoveryRequest{
		Node: &Node{
			Id:      nodeID,
			Cluster: c.cluster,
		},
		TypeUrl: "type.googleapis.com/envoy.config.listener.v3.Listener",
	}

	stream, err := c.sendDiscoveryRequest(ctx, req)
	if err != nil {
		return fmt.Errorf("failed to send LDS request: %w", err)
	}

	for {
		resp, err := stream.Recv()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("LDS stream error: %w", err)
		}

		listeners, err := c.parseListeners(resp)
		if err != nil {
			c.logger.Errorf("Failed to parse LDS response: %v", err)
			continue
		}

		c.cache.UpdateListeners(listeners)
		c.logger.Infof("Received %d listeners from LDS", len(listeners))

		ack := &DiscoveryRequest{
			Node:          req.Node,
			TypeUrl:       req.TypeUrl,
			VersionInfo:   resp.VersionInfo,
			ResponseNonce: resp.Nonce,
		}
		if err := stream.Send(ack); err != nil {
			c.logger.Errorf("Failed to send LDS ACK: %v", err)
		}
	}
}

func (c *GRPCClient) parseListeners(resp *DiscoveryResponse) ([]config.Listener, error) {
	listeners := make([]config.Listener, 0, len(resp.Resources))

	for _, res := range resp.Resources {
		listener, err := c.parseListenerResource(res)
		if err != nil {
			return nil, fmt.Errorf("failed to parse listener resource: %w", err)
		}
		listeners = append(listeners, listener)
	}

	return listeners, nil
}

func (c *GRPCClient) parseListenerResource(res *Resource) (config.Listener, error) {
	if res == nil {
		return config.Listener{}, fmt.Errorf("nil resource")
	}

	listener := config.Listener{
		Name:    res.Name,
		Address: res.Address,
		Port:    res.Port,
	}

	switch res.Protocol {
	case "HTTP", "HTTP2":
		listener.Protocol = types.ProtocolHTTP
	case "TCP":
		listener.Protocol = types.ProtocolTCP
	default:
		listener.Protocol = types.ProtocolTCP
	}

	if len(res.FilterChains) > 0 {
		listener.FilterChain = make([]config.FilterChain, 0, len(res.FilterChains))
		for _, fc := range res.FilterChains {
			filterChain := config.FilterChain{
				Name: fc.Name,
			}
			if len(fc.Filters) > 0 {
				filterChain.Filters = make([]config.Filter, 0, len(fc.Filters))
				for _, f := range fc.Filters {
					filter := config.Filter{
						Name:   f.Name,
						Type:   f.Type,
						Config: f.Config,
					}
					filterChain.Filters = append(filterChain.Filters, filter)
				}
			}
			listener.FilterChain = append(listener.FilterChain, filterChain)
		}
	}

	return listener, nil
}
