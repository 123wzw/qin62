package xds

import (
	"fmt"
	"time"

	"github.com/lightmesh/lightmesh/pkg/common/types"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	endpointv3 "github.com/envoyproxy/go-control-plane/envoy/config/endpoint/v3"
	clusterv3 "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	listenerv3 "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	route_matcherv3 "github.com/envoyproxy/go-control-plane/envoy/type/matcher/v3"
	hcmv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	tcp_proxyv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/tcp_proxy/v3"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/durationpb"
)

const (
	HTTPConnectionManagerFilterName = "envoy.filters.network.http_connection_manager"
	TCPProxyFilterName              = "envoy.filters.network.tcp_proxy"
	RouterFilterName                = "envoy.filters.http.router"
)

func convertHealthStatus(status types.HealthStatus) corev3.HealthStatus {
	switch status {
	case types.HealthStatusHealthy:
		return corev3.HealthStatus_HEALTHY
	case types.HealthStatusUnhealthy:
		return corev3.HealthStatus_UNHEALTHY
	case types.HealthStatusDegraded:
		return corev3.HealthStatus_DEGRADED
	default:
		return corev3.HealthStatus_UNKNOWN
	}
}

func convertStringMatch(match *types.StringMatch) *route_matcherv3.StringMatcher {
	if match == nil {
		return nil
	}
	if match.Exact != "" {
		return &route_matcherv3.StringMatcher{
			MatchPattern: &route_matcherv3.StringMatcher_Exact{
				Exact: match.Exact,
			},
		}
	}
	if match.Prefix != "" {
		return &route_matcherv3.StringMatcher{
			MatchPattern: &route_matcherv3.StringMatcher_Prefix{
				Prefix: match.Prefix,
			},
		}
	}
	if match.Regex != "" {
		return &route_matcherv3.StringMatcher{
			MatchPattern: &route_matcherv3.StringMatcher_SafeRegex{
				SafeRegex: &route_matcherv3.RegexMatcher{
					EngineType: &route_matcherv3.RegexMatcher_GoogleRe2{
						GoogleRe2: &route_matcherv3.RegexMatcher_GoogleRE2{},
					},
					Regex: match.Regex,
				},
			},
		}
	}
	return nil
}

func convertHeaderMatch(headerMatch *types.HeaderMatch) *routev3.HeaderMatcher {
	if headerMatch == nil {
		return nil
	}
	matcher := &routev3.HeaderMatcher{
		Name: headerMatch.Name,
	}
	if sm := convertStringMatch(&headerMatch.Value); sm != nil {
		if exact := sm.GetExact(); exact != "" {
			matcher.HeaderMatchSpecifier = &routev3.HeaderMatcher_ExactMatch{
				ExactMatch: exact,
			}
		} else if prefix := sm.GetPrefix(); prefix != "" {
			matcher.HeaderMatchSpecifier = &routev3.HeaderMatcher_PrefixMatch{
				PrefixMatch: prefix,
			}
		} else if regex := sm.GetSafeRegex(); regex != nil {
			matcher.HeaderMatchSpecifier = &routev3.HeaderMatcher_SafeRegexMatch{
				SafeRegexMatch: regex,
			}
		}
	}
	return matcher
}

func convertRouteMatch(rm *types.RouteMatch) []*routev3.HeaderMatcher {
	if rm == nil {
		return nil
	}
	var headers []*routev3.HeaderMatcher
	for _, h := range rm.Headers {
		if hm := convertHeaderMatch(&h); hm != nil {
			headers = append(headers, hm)
		}
	}
	return headers
}

func BuildEndpoint(clusterName string, endpoints []types.Endpoint) *endpointv3.ClusterLoadAssignment {
	var lbEndpoints []*endpointv3.LbEndpoint
	for _, ep := range endpoints {
		lbEndpoints = append(lbEndpoints, &endpointv3.LbEndpoint{
			HostIdentifier: &endpointv3.LbEndpoint_Endpoint{
				Endpoint: &endpointv3.Endpoint{
					Address: &corev3.Address{
						Address: &corev3.Address_SocketAddress{
							SocketAddress: &corev3.SocketAddress{
								Protocol: corev3.SocketAddress_TCP,
								Address:  ep.Address,
								PortSpecifier: &corev3.SocketAddress_PortValue{
									PortValue: uint32(ep.Port),
								},
							},
						},
					},
					HealthStatus: convertHealthStatus(ep.HealthStatus),
				},
			},
			HealthStatus: convertHealthStatus(ep.HealthStatus),
			LoadBalancingWeight: &corev3.UInt32Value{
				Value: uint32(ep.Weight),
			},
		})
	}

	return &endpointv3.ClusterLoadAssignment{
		ClusterName: clusterName,
		Endpoints: []*endpointv3.LocalityLbEndpoints{
			{
				LbEndpoints: lbEndpoints,
			},
		},
	}
}

func BuildCluster(service types.Service, policy *types.TrafficPolicy) *clusterv3.Cluster {
	cluster := &clusterv3.Cluster{
		Name:           fmt.Sprintf("%s.%s", service.Namespace, service.Name),
		ConnectTimeout: durationpb.New(5 * time.Second),
		ClusterDiscoveryType: &clusterv3.Cluster_Type{
			Type: clusterv3.Cluster_EDS,
		},
		EdsClusterConfig: &clusterv3.Cluster_EdsClusterConfig{
			EdsConfig: &corev3.ConfigSource{
				ConfigSourceSpecifier: &corev3.ConfigSource_Ads{
					Ads: &corev3.AggregatedConfigSource{},
				},
				ResourceApiVersion: corev3.ApiVersion_V3,
			},
		},
	}

	if policy != nil {
		if policy.LoadBalancer != nil {
			switch policy.LoadBalancer.Type {
			case "ROUND_ROBIN":
				cluster.LbPolicy = clusterv3.Cluster_ROUND_ROBIN
			case "LEAST_CONN":
				cluster.LbPolicy = clusterv3.Cluster_LEAST_REQUEST
			case "RANDOM":
				cluster.LbPolicy = clusterv3.Cluster_RANDOM
			case "RING_HASH":
				cluster.LbPolicy = clusterv3.Cluster_RING_HASH
			default:
				cluster.LbPolicy = clusterv3.Cluster_ROUND_ROBIN
			}
		}

		if policy.CircuitBreaker != nil {
			cluster.CircuitBreakers = &clusterv3.CircuitBreakers{
				Thresholds: []*clusterv3.CircuitBreakers_Thresholds{
					{
						MaxConnections: &corev3.UInt32Value{
							Value: uint32(policy.CircuitBreaker.MaxConcurrent),
						},
					},
				},
			}
		}

		if policy.ConnectionPool != nil {
			cluster.ConnectTimeout = durationpb.New(policy.ConnectionPool.ConnectTimeout)
		}

		if policy.OutlierDetection != nil {
			cluster.OutlierDetection = &clusterv3.OutlierDetection{
				Consecutive_5Xx: &corev3.UInt32Value{
					Value: uint32(policy.OutlierDetection.ConsecutiveErrors),
				},
				Interval:        durationpb.New(policy.OutlierDetection.Interval),
				BaseEjectionTime: durationpb.New(policy.OutlierDetection.BaseEjectionTime),
			}
		}
	}

	return cluster
}

func BuildRoute(route types.Route) (*routev3.Route, error) {
	envoyRoute := &routev3.Route{
		Name: route.Name,
	}

	if route.Match != nil {
		match := &routev3.RouteMatch{}
		if route.Match.Uri != nil {
			if sm := convertStringMatch(route.Match.Uri); sm != nil {
				if exact := sm.GetExact(); exact != "" {
					match.PathSpecifier = &routev3.RouteMatch_Path{Path: exact}
				} else if prefix := sm.GetPrefix(); prefix != "" {
					match.PathSpecifier = &routev3.RouteMatch_Prefix{Prefix: prefix}
				} else if regex := sm.GetSafeRegex(); regex != nil {
					match.PathSpecifier = &routev3.RouteMatch_SafeRegex{SafeRegex: regex}
				}
			}
		}
		match.Headers = convertRouteMatch(route.Match)
		envoyRoute.Match = match
	}

	if len(route.Routes) > 0 {
		var weightedClusters []*routev3.WeightedCluster_ClusterWeight
		for _, wr := range route.Routes {
			weightedClusters = append(weightedClusters, &routev3.WeightedCluster_ClusterWeight{
				Name:   fmt.Sprintf("%s.%s", wr.Namespace, wr.ServiceName),
				Weight: &corev3.UInt32Value{Value: uint32(wr.Weight)},
			})
		}
		envoyRoute.Action = &routev3.Route_Route{
			Route: &routev3.RouteAction{
				ClusterSpecifier: &routev3.RouteAction_WeightedClusters{
					WeightedClusters: &routev3.WeightedCluster{
						Clusters: weightedClusters,
					},
				},
				Timeout: durationpb.New(route.Timeout),
			},
		}

		if route.RetryPolicy != nil {
			envoyRoute.GetRoute().RetryPolicy = &routev3.RetryPolicy{
				NumRetries: &corev3.UInt32Value{
					Value: uint32(route.RetryPolicy.MaxRetries),
				},
				RetryOn:       route.RetryPolicy.RetryOn,
				PerTryTimeout: durationpb.New(route.RetryPolicy.PerTryTimeout),
			}
		}
	}

	return envoyRoute, nil
}

func BuildVirtualHost(vh types.VirtualHost) (*routev3.VirtualHost, error) {
	virtualHost := &routev3.VirtualHost{
		Name:    vh.Name,
		Domains: vh.Domains,
	}

	for _, r := range vh.Routes {
		route, err := BuildRoute(r)
		if err != nil {
			return nil, err
		}
		virtualHost.Routes = append(virtualHost.Routes, route)
	}

	return virtualHost, nil
}

func BuildRouteConfiguration(trafficRoute types.TrafficRoute) (*routev3.RouteConfiguration, error) {
	rc := &routev3.RouteConfiguration{
		Name: fmt.Sprintf("%s.%s", trafficRoute.Namespace, trafficRoute.Name),
	}

	for _, vh := range trafficRoute.VirtualHosts {
		virtualHost, err := BuildVirtualHost(vh)
		if err != nil {
			return nil, err
		}
		rc.VirtualHosts = append(rc.VirtualHosts, virtualHost)
	}

	return rc, nil
}

func BuildHTTPConnectionManager(routeConfigName string) (*hcmv3.HttpConnectionManager, error) {
	routerConfig, err := anypb.New(&hcmv3.HttpFilter{
		Name: RouterFilterName,
	})
	if err != nil {
		return nil, err
	}

	hcm := &hcmv3.HttpConnectionManager{
		CodecType: hcmv3.HttpConnectionManager_AUTO,
		RouteSpecifier: &hcmv3.HttpConnectionManager_Rds{
			Rds: &hcmv3.Rds{
				RouteConfigName: routeConfigName,
				ConfigSource: &corev3.ConfigSource{
					ConfigSourceSpecifier: &corev3.ConfigSource_Ads{
						Ads: &corev3.AggregatedConfigSource{},
					},
					ResourceApiVersion: corev3.ApiVersion_V3,
				},
			},
		},
		HttpFilters: []*hcmv3.HttpFilter{
			{
				Name: RouterFilterName,
				ConfigType: &hcmv3.HttpFilter_TypedConfig{
					TypedConfig: routerConfig,
				},
			},
		},
		StatPrefix: "ingress_http",
	}

	return hcm, nil
}

func BuildTCPProxy(clusterName string) (*tcp_proxyv3.TcpProxy, error) {
	return &tcp_proxyv3.TcpProxy{
		StatPrefix: "tcp_proxy",
		ClusterSpecifier: &tcp_proxyv3.TcpProxy_Cluster{
			Cluster: clusterName,
		},
	}, nil
}

func BuildListener(port types.Port, routeConfigName string, protocol types.Protocol) (*listenerv3.Listener, error) {
	listener := &listenerv3.Listener{
		Name: fmt.Sprintf("listener_%s_%d", port.Name, port.Port),
		Address: &corev3.Address{
			Address: &corev3.Address_SocketAddress{
				SocketAddress: &corev3.SocketAddress{
					Protocol: corev3.SocketAddress_TCP,
					Address:  "0.0.0.0",
					PortSpecifier: &corev3.SocketAddress_PortValue{
						PortValue: uint32(port.Port),
					},
				},
			},
		},
	}

	switch protocol {
	case types.ProtocolHTTP, types.ProtocolHTTPS, types.ProtocolGRPC:
		hcm, err := BuildHTTPConnectionManager(routeConfigName)
		if err != nil {
			return nil, err
		}
		hcmAny, err := anypb.New(hcm)
		if err != nil {
			return nil, err
		}
		listener.FilterChains = []*listenerv3.FilterChain{
			{
				Filters: []*listenerv3.Filter{
					{
						Name: HTTPConnectionManagerFilterName,
						ConfigType: &listenerv3.Filter_TypedConfig{
							TypedConfig: hcmAny,
						},
					},
				},
			},
		}
	case types.ProtocolTCP:
		tcpProxy, err := BuildTCPProxy(routeConfigName)
		if err != nil {
			return nil, err
		}
		tcpAny, err := anypb.New(tcpProxy)
		if err != nil {
			return nil, err
		}
		listener.FilterChains = []*listenerv3.FilterChain{
			{
				Filters: []*listenerv3.Filter{
					{
						Name: TCPProxyFilterName,
						ConfigType: &listenerv3.Filter_TypedConfig{
							TypedConfig: tcpAny,
						},
					},
				},
			},
		}
	}

	return listener, nil
}
