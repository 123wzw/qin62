package xds

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/lightmesh/lightmesh/pkg/common/types"
)

func (c *GRPCClient) SubscribeRoutes(nodeID string) error {
	c.logger.Info("Subscribing to RDS")

	ctx, cancel := context.WithCancel(context.Background())

	c.mu.Lock()
	c.streams["rds"] = &streamInfo{
		cancel: cancel,
		subs:   nil,
	}
	c.mu.Unlock()

	ctx = c.createOutgoingContext(ctx)
	c.registerCancel("rds", cancel)

	go func() {
		for {
			select {
			case <-ctx.Done():
				c.logger.Info("RDS subscription stopped")
				return
			default:
				if err := c.streamRoutes(ctx, nodeID); err != nil {
					if ctx.Err() != nil {
						return
					}
					c.handleStreamDisconnect("RDS", err)
					backoffDuration := c.reconnectBackoff.NextBackOff()
					c.logger.Errorf("RDS stream error, reconnecting in %v: %v", backoffDuration, err)
					time.Sleep(backoffDuration)
				}
			}
		}
	}()

	return nil
}

func (c *GRPCClient) streamRoutes(ctx context.Context, nodeID string) error {
	c.logger.Debug("Starting RDS stream")

	req := &DiscoveryRequest{
		Node: &Node{
			Id:      nodeID,
			Cluster: c.cluster,
		},
		TypeUrl: "type.googleapis.com/envoy.config.route.v3.RouteConfiguration",
	}

	stream, err := c.sendDiscoveryRequest(ctx, req)
	if err != nil {
		return fmt.Errorf("failed to send RDS request: %w", err)
	}

	for {
		resp, err := stream.Recv()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("RDS stream error: %w", err)
		}

		routes, err := c.parseRoutes(resp)
		if err != nil {
			c.logger.Errorf("Failed to parse RDS response: %v", err)
			continue
		}

		c.cache.UpdateRoutes(routes)
		c.logger.Infof("Received %d route configurations from RDS", len(routes))

		ack := &DiscoveryRequest{
			Node:          req.Node,
			TypeUrl:       req.TypeUrl,
			VersionInfo:   resp.VersionInfo,
			ResponseNonce: resp.Nonce,
		}
		if err := stream.Send(ack); err != nil {
			c.logger.Errorf("Failed to send RDS ACK: %v", err)
		}
	}
}

func (c *GRPCClient) parseRoutes(resp *DiscoveryResponse) ([]types.TrafficRoute, error) {
	routes := make([]types.TrafficRoute, 0, len(resp.Resources))

	for _, res := range resp.Resources {
		route, err := c.parseRouteResource(res)
		if err != nil {
			return nil, fmt.Errorf("failed to parse route resource: %w", err)
		}
		routes = append(routes, route)
	}

	return routes, nil
}

func (c *GRPCClient) parseRouteResource(res *Resource) (types.TrafficRoute, error) {
	if res == nil {
		return types.TrafficRoute{}, fmt.Errorf("nil resource")
	}

	trafficRoute := types.TrafficRoute{
		Name:      res.Name,
		Namespace: res.Namespace,
	}

	if len(res.VirtualHosts) > 0 {
		trafficRoute.VirtualHosts = make([]types.VirtualHost, 0, len(res.VirtualHosts))
		for _, vh := range res.VirtualHosts {
			virtualHost := types.VirtualHost{
				Name:    vh.Name,
				Domains: vh.Domains,
			}
			if len(vh.Routes) > 0 {
				virtualHost.Routes = make([]types.Route, 0, len(vh.Routes))
				for _, r := range vh.Routes {
					route := types.Route{
						Name:    r.Name,
						Timeout: r.Timeout,
					}
					if r.Match != nil {
						route.Match = &types.RouteMatch{}
						if r.Match.Uri != nil {
							route.Match.Uri = &types.StringMatch{
								Exact:  r.Match.Uri.Exact,
								Prefix: r.Match.Uri.Prefix,
								Regex:  r.Match.Uri.Regex,
							}
						}
						if r.Match.Method != nil {
							route.Match.Method = &types.StringMatch{
								Exact:  r.Match.Method.Exact,
								Prefix: r.Match.Method.Prefix,
								Regex:  r.Match.Method.Regex,
							}
						}
						if len(r.Match.Headers) > 0 {
							route.Match.Headers = make([]types.HeaderMatch, 0, len(r.Match.Headers))
							for _, h := range r.Match.Headers {
								route.Match.Headers = append(route.Match.Headers, types.HeaderMatch{
									Name: h.Name,
									Value: types.StringMatch{
										Exact:  h.Value.Exact,
										Prefix: h.Value.Prefix,
										Regex:  h.Value.Regex,
									},
								})
							}
						}
					}
					if len(r.Routes) > 0 {
						route.Routes = make([]types.WeightedRoute, 0, len(r.Routes))
						for _, wr := range r.Routes {
							route.Routes = append(route.Routes, types.WeightedRoute{
								ServiceName: wr.ServiceName,
								Namespace:   wr.Namespace,
								Weight:      wr.Weight,
							})
						}
					}
					if r.RetryPolicy != nil {
						route.RetryPolicy = &types.RetryPolicy{
							MaxRetries:   r.RetryPolicy.MaxRetries,
							RetryOn:      r.RetryPolicy.RetryOn,
							PerTryTimeout: r.RetryPolicy.PerTryTimeout,
						}
					}
					if r.FaultInjection != nil {
						route.FaultInjection = &types.FaultInjection{}
						if r.FaultInjection.Delay != nil {
							route.FaultInjection.Delay = &types.DelayInjection{
								Percentage: r.FaultInjection.Delay.Percentage,
								Delay:      r.FaultInjection.Delay.Delay,
							}
						}
						if r.FaultInjection.Abort != nil {
							route.FaultInjection.Abort = &types.ErrorInjection{
								Percentage: r.FaultInjection.Abort.Percentage,
								StatusCode: r.FaultInjection.Abort.StatusCode,
							}
						}
					}
					virtualHost.Routes = append(virtualHost.Routes, route)
				}
			}
			trafficRoute.VirtualHosts = append(trafficRoute.VirtualHosts, virtualHost)
		}
	}

	return trafficRoute, nil
}
