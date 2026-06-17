package xds

import (
	"context"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/lightmesh/lightmesh/pkg/common/types"
	"github.com/lightmesh/lightmesh/pkg/xds/cache"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	discoveryv3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
	"github.com/sirupsen/logrus"
)

type Server struct {
	discoveryv3.UnimplementedAggregatedDiscoveryServiceServer

	cache   *cache.SnapshotCache
	lds     *LDS
	rds     *RDS
	cds     *CDS
	eds     *EDS
	server  *grpc.Server
	address string
	logger  *logrus.Entry
	mu      sync.RWMutex
}

type ServerConfig struct {
	Address string
	Port    int
	Cache   *cache.SnapshotCache
}

func NewServer(cfg *ServerConfig, lds *LDS, rds *RDS, cds *CDS, eds *EDS, logger *logrus.Logger) *Server {
	return &Server{
		cache:   cfg.Cache,
		lds:     lds,
		rds:     rds,
		cds:     cds,
		eds:     eds,
		address: fmt.Sprintf("%s:%d", cfg.Address, cfg.Port),
		logger:  logger.WithField("module", "xds-server"),
	}
}

func (s *Server) DeltaAggregatedResources(stream discoveryv3.AggregatedDiscoveryService_DeltaAggregatedResourcesServer) error {
	s.logger.Info("New Delta ADS stream connection")

	node, err := s.receiveInitialRequest(stream)
	if err != nil {
		s.logger.Errorf("Failed to receive initial request: %v", err)
		return err
	}

	nodeID := node.GetId()
	s.logger.Infof("Client connected: node=%s, cluster=%s", nodeID, node.GetCluster())

	ctx, cancel := context.WithCancel(stream.Context())
	defer cancel()

	watchChan, err := s.cache.CreateWatcher(nodeID)
	if err != nil {
		s.logger.Errorf("Failed to create watcher for node %s: %v", nodeID, err)
		return status.Errorf(codes.Internal, "failed to create watcher: %v", err)
	}
	defer s.cache.RemoveWatcher(nodeID)

	go s.sendUpdates(ctx, stream, nodeID, watchChan)

	return s.receiveRequests(ctx, stream, nodeID)
}

func (s *Server) receiveInitialRequest(stream discoveryv3.AggregatedDiscoveryService_DeltaAggregatedResourcesServer) (*corev3.Node, error) {
	req, err := stream.Recv()
	if err != nil {
		return nil, err
	}

	if req.Node == nil {
		return nil, status.Errorf(codes.InvalidArgument, "node is required in initial request")
	}

	return req.Node, nil
}

func (s *Server) receiveRequests(ctx context.Context, stream discoveryv3.AggregatedDiscoveryService_DeltaAggregatedResourcesServer, nodeID string) error {
	for {
		select {
		case <-ctx.Done():
			s.logger.Infof("Context done for node %s, stopping receive loop", nodeID)
			return nil
		default:
			req, err := stream.Recv()
			if err != nil {
				s.logger.Errorf("Error receiving request from node %s: %v", nodeID, err)
				return err
			}

			if err := s.handleRequest(nodeID, req); err != nil {
				s.logger.Errorf("Error handling request from node %s: %v", nodeID, err)
			}
		}
	}
}

func (s *Server) handleRequest(nodeID string, req *discoveryv3.DeltaDiscoveryRequest) error {
	s.logger.Debugf("Received Delta request from node %s: type_url=%s, resource_names=%v",
		nodeID, req.TypeUrl, req.ResourceNamesSubscribe)

	s.mu.RLock()
	defer s.mu.RUnlock()

	switch req.TypeUrl {
	case s.lds.TypeURL():
		return s.handleListenerRequest(nodeID, req)
	case s.rds.TypeURL():
		return s.handleRouteRequest(nodeID, req)
	case s.cds.TypeURL():
		return s.handleClusterRequest(nodeID, req)
	case s.eds.TypeURL():
		return s.handleEndpointRequest(nodeID, req)
	default:
		s.logger.Warnf("Unknown type URL: %s", req.TypeUrl)
		return status.Errorf(codes.InvalidArgument, "unknown type URL: %s", req.TypeUrl)
	}
}

func (s *Server) handleListenerRequest(nodeID string, req *discoveryv3.DeltaDiscoveryRequest) error {
	return s.cache.SubscribeResources(nodeID, s.lds.TypeURL(), req.ResourceNamesSubscribe)
}

func (s *Server) handleRouteRequest(nodeID string, req *discoveryv3.DeltaDiscoveryRequest) error {
	return s.cache.SubscribeResources(nodeID, s.rds.TypeURL(), req.ResourceNamesSubscribe)
}

func (s *Server) handleClusterRequest(nodeID string, req *discoveryv3.DeltaDiscoveryRequest) error {
	return s.cache.SubscribeResources(nodeID, s.cds.TypeURL(), req.ResourceNamesSubscribe)
}

func (s *Server) handleEndpointRequest(nodeID string, req *discoveryv3.DeltaDiscoveryRequest) error {
	return s.cache.SubscribeResources(nodeID, s.eds.TypeURL(), req.ResourceNamesSubscribe)
}

func (s *Server) sendUpdates(ctx context.Context, stream discoveryv3.AggregatedDiscoveryService_DeltaAggregatedResourcesServer,
	nodeID string, watchChan <-chan *cache.WatchEvent) {

	for {
		select {
		case <-ctx.Done():
			s.logger.Infof("Context done for node %s, stopping send loop", nodeID)
			return
		case event, ok := <-watchChan:
			if !ok {
				s.logger.Infof("Watch channel closed for node %s", nodeID)
				return
			}

			resp, err := s.buildDeltaResponse(nodeID, event)
			if err != nil {
				s.logger.Errorf("Failed to build delta response for node %s: %v", nodeID, err)
				continue
			}

			if err := stream.Send(resp); err != nil {
				s.logger.Errorf("Failed to send delta response to node %s: %v", nodeID, err)
				return
			}

			s.logger.Debugf("Sent delta response to node %s: type_url=%s, added=%d, removed=%d",
				nodeID, event.TypeURL, len(event.Added), len(event.Removed))
		}
	}
}

func (s *Server) buildDeltaResponse(nodeID string, event *cache.WatchEvent) (*discoveryv3.DeltaDiscoveryResponse, error) {
	resp := &discoveryv3.DeltaDiscoveryResponse{
		TypeUrl:             event.TypeURL,
		Nonce:               fmt.Sprintf("%d", time.Now().UnixNano()),
		SystemVersionInfo:   fmt.Sprintf("%d", event.Version),
	}

	for _, res := range event.Added {
		any, err := anypb.New(res)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal resource: %v", err)
		}

		name, err := s.getResourceName(res)
		if err != nil {
			return nil, fmt.Errorf("failed to get resource name: %v", err)
		}

		resp.Resources = append(resp.Resources, &discoveryv3.Resource{
			Name:     name,
			Resource: any,
			Version:  fmt.Sprintf("%d", event.Version),
		})
	}

	for _, name := range event.Removed {
		resp.RemovedResources = append(resp.RemovedResources, name)
	}

	return resp, nil
}

func (s *Server) getResourceName(res proto.Message) (string, error) {
	switch r := res.(type) {
	case interface{ GetName() string }:
		return r.GetName(), nil
	default:
		return "", fmt.Errorf("resource does not implement GetName(): %T", res)
	}
}

func (s *Server) StreamAggregatedResources(stream discoveryv3.AggregatedDiscoveryService_StreamAggregatedResourcesServer) error {
	return status.Errorf(codes.Unimplemented, "StreamAggregatedResources is not implemented, use DeltaAggregatedResources")
}

func (s *Server) FetchAggregatedResources(ctx context.Context, req *discoveryv3.DiscoveryRequest) (*discoveryv3.DiscoveryResponse, error) {
	return nil, status.Errorf(codes.Unimplemented, "FetchAggregatedResources is not implemented")
}

func (s *Server) Start() error {
	s.logger.Infof("Starting xDS server on %s", s.address)

	lis, err := net.Listen("tcp", s.address)
	if err != nil {
		return fmt.Errorf("failed to listen on %s: %v", s.address, err)
	}

	s.server = grpc.NewServer()
	discoveryv3.RegisterAggregatedDiscoveryServiceServer(s.server, s)

	go func() {
		if err := s.server.Serve(lis); err != nil {
			s.logger.Errorf("gRPC server error: %v", err)
		}
	}()

	s.logger.Info("xDS server started successfully")
	return nil
}

func (s *Server) Stop() {
	s.logger.Info("Stopping xDS server")
	if s.server != nil {
		s.server.GracefulStop()
	}
	s.logger.Info("xDS server stopped")
}

func (s *Server) UpdateConfiguration(node string, services []types.Service,
	trafficRoutes []types.TrafficRoute, endpoints map[string][]types.Endpoint,
	policies map[string]*types.TrafficPolicy) error {

	s.logger.Infof("Updating configuration for node: %s", node)

	if err := s.lds.GenerateListeners(node, services, trafficRoutes); err != nil {
		return fmt.Errorf("failed to generate listeners: %v", err)
	}

	if err := s.rds.GenerateRoutes(node, trafficRoutes); err != nil {
		return fmt.Errorf("failed to generate routes: %v", err)
	}

	if err := s.cds.GenerateClusters(node, services, policies); err != nil {
		return fmt.Errorf("failed to generate clusters: %v", err)
	}

	if err := s.eds.GenerateEndpoints(node, endpoints); err != nil {
		return fmt.Errorf("failed to generate endpoints: %v", err)
	}

	if err := s.cache.CreateSnapshot(node); err != nil {
		return fmt.Errorf("failed to create snapshot: %v", err)
	}

	s.logger.Infof("Configuration updated successfully for node: %s", node)
	return nil
}

func (s *Server) RemoveNode(node string) error {
	s.logger.Infof("Removing configuration for node: %s", node)

	if err := s.lds.RemoveListeners(node); err != nil {
		s.logger.Warnf("Failed to remove listeners for node %s: %v", node, err)
	}
	if err := s.rds.RemoveRoutes(node); err != nil {
		s.logger.Warnf("Failed to remove routes for node %s: %v", node, err)
	}
	if err := s.cds.RemoveClusters(node); err != nil {
		s.logger.Warnf("Failed to remove clusters for node %s: %v", node, err)
	}
	if err := s.eds.RemoveEndpoints(node); err != nil {
		s.logger.Warnf("Failed to remove endpoints for node %s: %v", node, err)
	}

	s.cache.RemoveSnapshot(node)
	s.cache.RemoveWatcher(node)

	s.logger.Infof("Node %s configuration removed successfully", node)
	return nil
}
