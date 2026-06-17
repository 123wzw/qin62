package xds

import (
	"sync"

	"github.com/lightmesh/lightmesh/pkg/common/types"
	"github.com/lightmesh/lightmesh/pkg/config"
)

type ConfigCache interface {
	UpdateListeners(listeners []config.Listener)
	UpdateRoutes(routes []types.TrafficRoute)
	UpdateClusters(clusters []config.Cluster)
	UpdateEndpoints(clusterName string, endpoints []types.Endpoint)
	GetListeners() []config.Listener
	GetRoutes() []types.TrafficRoute
	GetClusters() []config.Cluster
	GetEndpoints(clusterName string) []types.Endpoint
	AddListener(name string, listener config.Listener)
	RemoveListener(name string)
	AddRoute(name string, route types.TrafficRoute)
	RemoveRoute(name string)
	AddCluster(name string, cluster config.Cluster)
	RemoveCluster(name string)
	RegisterListenerChangeCallback(callback func([]config.Listener))
	RegisterRouteChangeCallback(callback func([]types.TrafficRoute))
	RegisterClusterChangeCallback(callback func([]config.Cluster))
	RegisterEndpointChangeCallback(callback func(string, []types.Endpoint))
}

type MemoryCache struct {
	mu                     sync.RWMutex
	listeners              map[string]config.Listener
	routes                 map[string]types.TrafficRoute
	clusters               map[string]config.Cluster
	endpoints              map[string][]types.Endpoint
	listenerCallbacks      []func([]config.Listener)
	routeCallbacks         []func([]types.TrafficRoute)
	clusterCallbacks       []func([]config.Cluster)
	endpointCallbacks      []func(string, []types.Endpoint)
}

func NewMemoryCache() *MemoryCache {
	return &MemoryCache{
		listeners:         make(map[string]config.Listener),
		routes:            make(map[string]types.TrafficRoute),
		clusters:          make(map[string]config.Cluster),
		endpoints:         make(map[string][]types.Endpoint),
		listenerCallbacks: make([]func([]config.Listener), 0),
		routeCallbacks:    make([]func([]types.TrafficRoute), 0),
		clusterCallbacks:  make([]func([]config.Cluster), 0),
		endpointCallbacks: make([]func(string, []types.Endpoint), 0),
	}
}

func (c *MemoryCache) UpdateListeners(listeners []config.Listener) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.listeners = make(map[string]config.Listener)
	for _, l := range listeners {
		c.listeners[l.Name] = l
	}
	c.notifyListenerCallbacks()
}

func (c *MemoryCache) UpdateRoutes(routes []types.TrafficRoute) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.routes = make(map[string]types.TrafficRoute)
	for _, r := range routes {
		c.routes[r.Name] = r
	}
	c.notifyRouteCallbacks()
}

func (c *MemoryCache) UpdateClusters(clusters []config.Cluster) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.clusters = make(map[string]config.Cluster)
	for _, cluster := range clusters {
		c.clusters[cluster.Name] = cluster
	}
	c.notifyClusterCallbacks()
}

func (c *MemoryCache) UpdateEndpoints(clusterName string, endpoints []types.Endpoint) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.endpoints[clusterName] = endpoints
	c.notifyEndpointCallbacks(clusterName, endpoints)
}

func (c *MemoryCache) GetListeners() []config.Listener {
	c.mu.RLock()
	defer c.mu.RUnlock()
	result := make([]config.Listener, 0, len(c.listeners))
	for _, l := range c.listeners {
		result = append(result, l)
	}
	return result
}

func (c *MemoryCache) GetRoutes() []types.TrafficRoute {
	c.mu.RLock()
	defer c.mu.RUnlock()
	result := make([]types.TrafficRoute, 0, len(c.routes))
	for _, r := range c.routes {
		result = append(result, r)
	}
	return result
}

func (c *MemoryCache) GetClusters() []config.Cluster {
	c.mu.RLock()
	defer c.mu.RUnlock()
	result := make([]config.Cluster, 0, len(c.clusters))
	for _, cluster := range c.clusters {
		result = append(result, cluster)
	}
	return result
}

func (c *MemoryCache) GetEndpoints(clusterName string) []types.Endpoint {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if eps, ok := c.endpoints[clusterName]; ok {
		result := make([]types.Endpoint, len(eps))
		copy(result, eps)
		return result
	}
	return nil
}

func (c *MemoryCache) AddListener(name string, listener config.Listener) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.listeners[name] = listener
	c.notifyListenerCallbacks()
}

func (c *MemoryCache) RemoveListener(name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.listeners, name)
	c.notifyListenerCallbacks()
}

func (c *MemoryCache) AddRoute(name string, route types.TrafficRoute) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.routes[name] = route
	c.notifyRouteCallbacks()
}

func (c *MemoryCache) RemoveRoute(name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.routes, name)
	c.notifyRouteCallbacks()
}

func (c *MemoryCache) AddCluster(name string, cluster config.Cluster) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.clusters[name] = cluster
	c.notifyClusterCallbacks()
}

func (c *MemoryCache) RemoveCluster(name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.clusters, name)
	c.notifyClusterCallbacks()
}

func (c *MemoryCache) RegisterListenerChangeCallback(callback func([]config.Listener)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.listenerCallbacks = append(c.listenerCallbacks, callback)
}

func (c *MemoryCache) RegisterRouteChangeCallback(callback func([]types.TrafficRoute)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.routeCallbacks = append(c.routeCallbacks, callback)
}

func (c *MemoryCache) RegisterClusterChangeCallback(callback func([]config.Cluster)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.clusterCallbacks = append(c.clusterCallbacks, callback)
}

func (c *MemoryCache) RegisterEndpointChangeCallback(callback func(string, []types.Endpoint)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.endpointCallbacks = append(c.endpointCallbacks, callback)
}

func (c *MemoryCache) notifyListenerCallbacks() {
	listeners := c.GetListeners()
	for _, cb := range c.listenerCallbacks {
		cb(listeners)
	}
}

func (c *MemoryCache) notifyRouteCallbacks() {
	routes := c.GetRoutes()
	for _, cb := range c.routeCallbacks {
		cb(routes)
	}
}

func (c *MemoryCache) notifyClusterCallbacks() {
	clusters := c.GetClusters()
	for _, cb := range c.clusterCallbacks {
		cb(clusters)
	}
}

func (c *MemoryCache) notifyEndpointCallbacks(clusterName string, endpoints []types.Endpoint) {
	for _, cb := range c.endpointCallbacks {
		cb(clusterName, endpoints)
	}
}
