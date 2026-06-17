package proxy

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/lightmesh/lightmesh/pkg/common/logging"
	"github.com/lightmesh/lightmesh/pkg/common/types"
	"github.com/lightmesh/lightmesh/pkg/config"
	"github.com/lightmesh/lightmesh/pkg/proxy/xds"
	"github.com/lightmesh/lightmesh/pkg/traffic"
	"github.com/lightmesh/lightmesh/pkg/traffic/circuitbreaker"
	"github.com/lightmesh/lightmesh/pkg/traffic/loadbalancer"
	"github.com/lightmesh/lightmesh/pkg/traffic/ratelimit"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type Proxy interface {
	Start(ctx context.Context) error
	Stop() error
	AddListener(listener config.Listener) error
	RemoveListener(name string) error
	GetXDSClient() xds.XDSClient
	GetTrafficManager() *traffic.Manager
}

type SidecarProxy struct {
	mu              sync.RWMutex
	name            string
	namespace       string
	nodeID          string
	xdsClient       xds.XDSClient
	trafficManagers map[string]*traffic.Manager
	httpProxies     map[string]*HTTPProxy
	tcpProxies      map[string]*TCPProxy
	handlerChain    *HandlerChain
	logger          *logging.Logger
	adminServer     *http.Server
	metricsAddr     string
	config          *config.ProxyConfig
}

type SidecarProxyConfig struct {
	Name              string
	Namespace         string
	NodeID           string
	ControlPlaneAddr  string
	MetricsAddr      string
	TrafficManagers   map[string]*traffic.Manager
	XDSConfig        *xds.GRPCClientConfig
	InitialConfig   *config.ProxyConfig
}

func NewSidecarProxy(cfg SidecarProxyConfig) (*SidecarProxy, error) {
	if cfg.Name == "" {
		cfg.Name = "dataplane-sidecar"
	}
	if cfg.NodeID == "" {
		cfg.NodeID = cfg.Name
	}
	if cfg.TrafficManagers == nil {
		cfg.TrafficManagers = make(map[string]*traffic.Manager)
	}

	xdsCache := xds.NewMemoryCache()

	xdsCfg := cfg.XDSConfig
	if xdsCfg == nil {
		xdsCfg = &xds.GRPCClientConfig{
			ControlPlaneAddress: cfg.ControlPlaneAddr,
			NodeID:              cfg.NodeID,
			Cluster:             cfg.Namespace,
			Cache:               xdsCache,
		}
	}
	if xdsCfg.Cache == nil {
		xdsCfg.Cache = xdsCache
	}

	proxy := &SidecarProxy{
		name:            cfg.Name,
		namespace:       cfg.Namespace,
		nodeID:          cfg.NodeID,
		xdsClient:       xds.NewGRPCClient(*xdsCfg),
		trafficManagers: cfg.TrafficManagers,
		httpProxies:     make(map[string]*HTTPProxy),
		tcpProxies:      make(map[string]*TCPProxy),
		handlerChain:    NewHandlerChain(),
		logger:          logging.Default().WithFields(logging.Fields{
			"component": "sidecar-proxy",
			"name":      cfg.Name,
		}),
		metricsAddr: cfg.MetricsAddr,
		config:      cfg.InitialConfig,
	}

	proxy.setupDefaultMiddlewares()
	proxy.setupConfigCallbacks()

	if cfg.InitialConfig != nil {
		if err := proxy.applyConfig(cfg.InitialConfig); err != nil {
			return nil, err
		}
	}

	return proxy, nil
}

func (p *SidecarProxy) setupDefaultMiddlewares() {
	p.handlerChain.Use(
		TracingMiddleware("lightmesh.dataplane"),
		MetricsMiddleware(),
		LoggingMiddleware(p.logger),
		TimeoutMiddleware(30*time.Second),
	)
}

func (p *SidecarProxy) setupConfigCallbacks() {
	cache := p.xdsClient.GetCache()

	cache.RegisterListenerChangeCallback(p.onListenersChange)
	cache.RegisterClusterChangeCallback(p.onClustersChange)
	cache.RegisterEndpointChangeCallback(p.onEndpointsChange)
}

func (p *SidecarProxy) Start(ctx context.Context) error {
	p.logger.Info("Starting sidecar proxy")

	if err := p.xdsClient.Start(ctx); err != nil {
		return fmt.Errorf("failed to start xDS client: %w", err)
	}

	if err := p.xdsClient.SubscribeListeners(p.nodeID); err != nil {
		return fmt.Errorf("failed to subscribe LDS: %w", err)
	}

	if err := p.xdsClient.SubscribeRoutes(p.nodeID); err != nil {
		return fmt.Errorf("failed to subscribe RDS: %w", err)
	}

	if err := p.xdsClient.SubscribeClusters(p.nodeID); err != nil {
		return fmt.Errorf("failed to subscribe CDS: %w", err)
	}

	go p.startAdminServer(ctx)

	p.logger.Info("Sidecar proxy started successfully")
	return nil
}

func (p *SidecarProxy) Stop() error {
	p.logger.Info("Stopping sidecar proxy")

	p.mu.Lock()
	defer p.mu.Unlock()

	for name, proxy := range p.httpProxies {
		p.logger.Infof("Stopping HTTP proxy: %s", name)
	}
	for name, proxy := range p.tcpProxies {
		p.logger.Infof("Stopping TCP proxy: %s", name)
	}

	if p.adminServer != nil {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := p.adminServer.Shutdown(shutdownCtx); err != nil {
			p.logger.Errorf("Admin server shutdown error: %v", err)
		}
	}

	if err := p.xdsClient.Stop(); err != nil {
		return fmt.Errorf("failed to stop xDS client: %w", err)
	}

	p.logger.Info("Sidecar proxy stopped")
	return nil
}

func (p *SidecarProxy) AddListener(listener config.Listener) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.logger.Infof("Adding listener: %s (%s:%d/%s)", listener.Name, listener.Address, listener.Port, listener.Protocol)

	trafficManager := p.getOrCreateTrafficManager(listener.Name)
	handler := p.handlerChain.Then(TrafficManagementMiddleware(trafficManager))

	switch listener.Protocol {
	case types.ProtocolHTTP, types.ProtocolHTTPS, types.ProtocolGRPC:
		httpProxy := NewHTTPProxy(HTTPProxyConfig{
			Listener: listener,
			Handler:  handler,
		})
		p.httpProxies[listener.Name] = httpProxy

		go func() {
			proxyCtx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if err := httpProxy.Start(proxyCtx); err != nil {
				p.logger.WithError(err).Errorf("HTTP proxy %s failed", listener.Name)
			}
		}()

	case types.ProtocolTCP:
		tcpProxy := NewTCPProxy(TCPProxyConfig{
			Listener: listener,
			Handler:  handler,
		})
		p.tcpProxies[listener.Name] = tcpProxy

		go func() {
			proxyCtx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if err := tcpProxy.Start(proxyCtx); err != nil {
				p.logger.WithError(err).Errorf("TCP proxy %s failed", listener.Name)
			}
		}()

	default:
		return fmt.Errorf("unsupported protocol: %s", listener.Protocol)
	}

	p.logger.Infof("Listener %s added successfully", listener.Name)
	return nil
}

func (p *SidecarProxy) RemoveListener(name string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.logger.Infof("Removing listener: %s", name)

	if httpProxy, ok := p.httpProxies[name]; ok {
		delete(p.httpProxies, name)
		p.logger.Infof("HTTP proxy %s removed", name)
	}

	if tcpProxy, ok := p.tcpProxies[name]; ok {
		delete(p.tcpProxies, name)
		p.logger.Infof("TCP proxy %s removed", name)
	}

	delete(p.trafficManagers, name)
	return nil
}

func (p *SidecarProxy) GetXDSClient() xds.XDSClient {
	return p.xdsClient
}

func (p *SidecarProxy) GetTrafficManager() *traffic.Manager {
	p.mu.RLock()
	defer p.mu.RUnlock()

	if len(p.trafficManagers) > 0 {
		for _, tm := range p.trafficManagers {
			return tm
		}
	}
	return nil
}

func (p *SidecarProxy) getOrCreateTrafficManager(listenerName string) *traffic.Manager {
	if tm, ok := p.trafficManagers[listenerName]; ok {
		return tm
	}

	tm := traffic.NewManager(traffic.ManagerConfig{
		LoadBalancerType: "round_robin",
		RateLimiterType:  "token_bucket",
		RateLimit:        1000,
		RouterType:       "weighted",
	})
	p.trafficManagers[listenerName] = tm
	return tm
}

func (p *SidecarProxy) onListenersChange(listeners []config.Listener) {
	p.logger.Infof("Received %d listeners from xDS", len(listeners))

	existingListeners := make(map[string]bool)
	for _, l := range listeners {
		existingListeners[l.Name] = true
		if err := p.AddListener(l); err != nil {
			p.logger.WithError(err).Errorf("Failed to add listener %s", l.Name)
		}
	}

	p.mu.RLock()
	for name := range p.httpProxies {
		if !existingListeners[name] {
			p.mu.RUnlock()
			if err := p.RemoveListener(name); err != nil {
				p.logger.WithError(err).Errorf("Failed to remove listener %s", name)
			}
			p.mu.RLock()
		}
	}
	for name := range p.tcpProxies {
		if !existingListeners[name] {
			p.mu.RUnlock()
			if err := p.RemoveListener(name); err != nil {
				p.logger.WithError(err).Errorf("Failed to remove listener %s", name)
			}
			p.mu.RLock()
		}
	}
	p.mu.RUnlock()
}

func (p *SidecarProxy) onClustersChange(clusters []config.Cluster) {
	p.logger.Infof("Received %d clusters from xDS", len(clusters))

	for _, cluster := range clusters {
		p.logger.Debugf("Processing cluster: %s", cluster.Name)

		if len(cluster.Endpoints) > 0 {
			p.updateClusterEndpoints(cluster.Name, cluster.Endpoints)
		}

		if cluster.TrafficPolicy != nil {
			p.applyTrafficPolicy(cluster)
		}
	}

	clusterNames := make([]string, 0, len(clusters))
	for _, c := range clusters {
		clusterNames = append(clusterNames, c.Name)
	}

	if err := p.xdsClient.SubscribeEndpoints(p.nodeID, clusterNames); err != nil {
		p.logger.WithError(err).Error("Failed to subscribe EDS")
	}
}

func (p *SidecarProxy) onEndpointsChange(clusterName string, endpoints []types.Endpoint) {
	p.logger.Infof("Received %d endpoints for cluster %s from xDS", len(endpoints), clusterName)
	p.updateClusterEndpoints(clusterName, endpoints)
}

func (p *SidecarProxy) updateClusterEndpoints(clusterName string, endpoints []types.Endpoint) {
	p.mu.Lock()
	defer p.mu.Unlock()

	lbEndpoints := make([]loadbalancer.Endpoint, 0, len(endpoints))
	for _, ep := range endpoints {
		if ep.HealthStatus == types.HealthStatusHealthy {
			lbEndpoints = append(lbEndpoints, loadbalancer.Endpoint{
				Addr:   fmt.Sprintf("%s:%d", ep.Address, ep.Port),
				Weight: ep.Weight,
				Tags:   ep.Labels,
			})
		}
	}

	for _, tm := range p.trafficManagers {
		tm.UpdateEndpoints(lbEndpoints)
	}

	p.logger.Infof("Updated %d endpoints for cluster %s", len(lbEndpoints), clusterName)
}

func (p *SidecarProxy) applyTrafficPolicy(cluster config.Cluster) {
	p.mu.Lock()
	defer p.mu.Unlock()

	policy := cluster.TrafficPolicy
	if policy == nil {
		return
	}

	for _, tm := range p.trafficManagers {
		if policy.LoadBalancer != nil {
			lbType := policy.LoadBalancer.Type
			endpoints := tm.GetLoadBalancer().GetEndpoints()

			var newLB loadbalancer.LoadBalancer
			switch lbType {
			case "round_robin":
				newLB = loadbalancer.NewRoundRobin(endpoints)
			case "weighted_round_robin":
				newLB = loadbalancer.NewWeightedRoundRobin(endpoints)
			case "least_conn":
				newLB = loadbalancer.NewLeastConn(endpoints)
			case "random":
				newLB = loadbalancer.NewRandom(endpoints)
			default:
				newLB = loadbalancer.NewRoundRobin(endpoints)
			}
			tm.SetLoadBalancer(newLB)
			p.logger.Infof("Updated load balancer to %s for cluster %s", lbType, cluster.Name)
		}

		if policy.CircuitBreaker != nil {
			cbConfig := &circuitbreaker.Config{
				ErrorRateThreshold:   policy.CircuitBreaker.ErrorRateThreshold,
				HalfOpenMaxCalls: policy.CircuitBreaker.HalfOpenMaxCalls,
				MaxConcurrent:    policy.CircuitBreaker.MaxConcurrent,
				SleepWindow:    policy.CircuitBreaker.SleepWindow,
				MinRequestAmount: policy.CircuitBreaker.MinRequestAmount,
				StatInterval:    policy.CircuitBreaker.StatInterval,
			}
			tm.SetCircuitBreaker(circuitbreaker.NewCircuitBreaker(*cbConfig))
			p.logger.Infof("Updated circuit breaker for cluster %s", cluster.Name)
		}

		if policy.RateLimit != nil {
			var newRL ratelimit.RateLimiter
			switch policy.RateLimit.Algorithm {
			case types.RateLimitAlgorithmTokenBucket:
				if policy.RateLimit.TokenBucket != nil {
					refillInterval := policy.RateLimit.TokenBucket.RefillInterval
					if refillInterval == 0 {
						refillInterval = time.Second
					}
					newRL = ratelimit.NewTokenBucket(
						float64(policy.RateLimit.TokenBucket.RefillRate),
						int64(policy.RateLimit.TokenBucket.MaxTokens),
					)
				} else {
					newRL = ratelimit.NewTokenBucket(float64(policy.RateLimit.QPS), int64(policy.RateLimit.Burst))
				}
			case types.RateLimitAlgorithmSlidingWindow:
				newRL = ratelimit.NewSlidingWindowLimiter(policy.RateLimit.QPS, time.Minute)
			default:
				newRL = ratelimit.NewTokenBucket(float64(policy.RateLimit.QPS), int64(policy.RateLimit.Burst))
			}
			tm.SetRateLimiter(newRL)
			p.logger.Infof("Updated rate limiter for cluster %s", cluster.Name)
		}
	}
}

func (p *SidecarProxy) applyConfig(cfg *config.ProxyConfig) error {
	p.logger.Infof("Applying initial config with %d listeners", len(cfg.Listeners))

	for _, listener := range cfg.Listeners {
		if err := p.AddListener(listener); err != nil {
			return fmt.Errorf("failed to add listener %s: %w", listener.Name, err)
		}
	}

	for _, cluster := range cfg.Clusters {
		p.applyTrafficPolicy(cluster)
	}

	return nil
}

func (p *SidecarProxy) startAdminServer(ctx context.Context) {
	if p.metricsAddr == "" {
		p.metricsAddr = ":9090"
	}

	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.Handler())
	mux.HandleFunc("/health", p.handleHealthCheck)
	mux.HandleFunc("/config", p.handleConfigDump)

	p.adminServer = &http.Server{
		Addr:    p.metricsAddr,
		Handler: mux,
	}

	p.logger.Infof("Starting admin server on %s", p.metricsAddr)

	go func() {
		if err := p.adminServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			p.logger.WithError(err).Error("Admin server error")
		}
	}()

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := p.adminServer.Shutdown(shutdownCtx); err != nil {
			p.logger.WithError(err).Error("Admin server shutdown error")
		}
	}()
}

func (p *SidecarProxy) handleHealthCheck(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"status":"healthy"}`))
}

func (p *SidecarProxy) handleConfigDump(w http.ResponseWriter, r *http.Request) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	cache := p.xdsClient.GetCache()
	listeners := cache.GetListeners()
	clusters := cache.GetClusters()
	routes := cache.GetRoutes()

	response := fmt.Sprintf(`{"listeners": %d, "clusters": %d, "routes": %d}`,
		len(listeners), len(clusters), len(routes))

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(response))
}
