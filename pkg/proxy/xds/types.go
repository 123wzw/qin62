package xds

import (
	"context"
	"fmt"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

type Node struct {
	Id       string
	Cluster  string
	Metadata map[string]string
}

type DiscoveryRequest struct {
	Node          *Node
	TypeUrl       string
	VersionInfo   string
	ResponseNonce string
	ResourceNames []string
}

type DiscoveryResponse struct {
	VersionInfo string
	Resources   []*Resource
	Nonce       string
	TypeUrl     string
}

type Resource struct {
	Name         string
	Address      string
	Port         int
	Protocol     string
	FilterChains []*FilterChain
	VirtualHosts []*VirtualHost
	Endpoints    []*Endpoint
	LbPolicy     string
	ServiceName  string
	Namespace    string
	Metadata     map[string]string
}

type FilterChain struct {
	Name    string
	Filters []*Filter
}

type Filter struct {
	Name   string
	Type   string
	Config map[string]interface{}
}

type VirtualHost struct {
	Name    string
	Domains []string
	Routes  []*Route
}

type Route struct {
	Name           string
	Match          *RouteMatch
	Routes         []*WeightedRoute
	Timeout        time.Duration
	RetryPolicy    *RetryPolicy
	FaultInjection *FaultInjection
}

type RouteMatch struct {
	Headers []HeaderMatch
	Uri     *StringMatch
	Method  *StringMatch
}

type StringMatch struct {
	Exact  string
	Prefix string
	Regex  string
}

type HeaderMatch struct {
	Name  string
	Value StringMatch
}

type WeightedRoute struct {
	ServiceName string
	Namespace   string
	Weight      int
}

type RetryPolicy struct {
	MaxRetries    int
	RetryOn       string
	PerTryTimeout time.Duration
}

type FaultInjection struct {
	Delay *DelayInjection
	Abort *ErrorInjection
}

type DelayInjection struct {
	Percentage float64
	Delay      time.Duration
}

type ErrorInjection struct {
	Percentage float64
	StatusCode int
}

type Endpoint struct {
	Address      string
	Port         int
	HealthStatus string
	Weight       int
	Labels       map[string]string
}

type DiscoveryClient interface {
	Send(*DiscoveryRequest) error
	Recv() (*DiscoveryResponse, error)
	CloseSend() error
}

type AggregatedDiscoveryServiceClient interface {
	StreamAggregatedResources(ctx context.Context, opts ...grpc.CallOption) (AggregatedDiscoveryService_StreamAggregatedResourcesClient, error)
}

type AggregatedDiscoveryService_StreamAggregatedResourcesClient interface {
	Send(*DiscoveryRequest) error
	Recv() (*DiscoveryResponse, error)
	grpc.ClientStream
}

type aggregatedDiscoveryServiceClient struct {
	cc *grpc.ClientConn
}

func NewAggregatedDiscoveryServiceClient(cc *grpc.ClientConn) AggregatedDiscoveryServiceClient {
	return &aggregatedDiscoveryServiceClient{cc: cc}
}

func (c *aggregatedDiscoveryServiceClient) StreamAggregatedResources(ctx context.Context, opts ...grpc.CallOption) (AggregatedDiscoveryService_StreamAggregatedResourcesClient, error) {
	stream, err := c.cc.NewStream(ctx, &grpc.StreamDesc{
		StreamName:    "StreamAggregatedResources",
		ServerStreams: true,
		ClientStreams: true,
	}, "/envoy.service.discovery.v3.AggregatedDiscoveryService/StreamAggregatedResources", opts...)
	if err != nil {
		return nil, err
	}
	return &aggregatedDiscoveryServiceStreamAggregatedResourcesClient{stream: stream}, nil
}

type aggregatedDiscoveryServiceStreamAggregatedResourcesClient struct {
	stream grpc.ClientStream
}

func (x *aggregatedDiscoveryServiceStreamAggregatedResourcesClient) Send(m *DiscoveryRequest) error {
	return x.stream.SendMsg(m)
}

func (x *aggregatedDiscoveryServiceStreamAggregatedResourcesClient) Recv() (*DiscoveryResponse, error) {
	m := new(DiscoveryResponse)
	if err := x.stream.RecvMsg(m); err != nil {
		return nil, err
	}
	return m, nil
}

func (x *aggregatedDiscoveryServiceStreamAggregatedResourcesClient) Header() (metadata.MD, error) {
	return x.stream.Header()
}

func (x *aggregatedDiscoveryServiceStreamAggregatedResourcesClient) Trailer() metadata.MD {
	return x.stream.Trailer()
}

func (x *aggregatedDiscoveryServiceStreamAggregatedResourcesClient) CloseSend() error {
	return x.stream.CloseSend()
}

func (x *aggregatedDiscoveryServiceStreamAggregatedResourcesClient) Context() context.Context {
	return x.stream.Context()
}

func (x *aggregatedDiscoveryServiceStreamAggregatedResourcesClient) SendMsg(m interface{}) error {
	return x.stream.SendMsg(m)
}

func (x *aggregatedDiscoveryServiceStreamAggregatedResourcesClient) RecvMsg(m interface{}) error {
	return x.stream.RecvMsg(m)
}

type discoveryStream struct {
	ctx    context.Context
	client AggregatedDiscoveryService_StreamAggregatedResourcesClient
}

func (s *discoveryStream) Send(req *DiscoveryRequest) error {
	return s.client.Send(req)
}

func (s *discoveryStream) Recv() (*DiscoveryResponse, error) {
	return s.client.Recv()
}

func (s *discoveryStream) CloseSend() error {
	return s.client.CloseSend()
}

func (c *GRPCClient) sendDiscoveryRequest(ctx context.Context, req *DiscoveryRequest) (DiscoveryClient, error) {
	if c.conn == nil {
		return nil, fmt.Errorf("not connected to control plane")
	}

	adsClient := NewAggregatedDiscoveryServiceClient(c.conn)
	stream, err := adsClient.StreamAggregatedResources(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to create ADS stream: %w", err)
	}

	ds := &discoveryStream{
		ctx:    ctx,
		client: stream,
	}

	if err := ds.Send(req); err != nil {
		return nil, fmt.Errorf("failed to send discovery request: %w", err)
	}

	return ds, nil
}

func convertToDiscoveryRequest(req *DiscoveryRequest) *DiscoveryRequest {
	return req
}

func convertFromDiscoveryResponse(resp *DiscoveryResponse) *DiscoveryResponse {
	return resp
}
