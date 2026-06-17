package discovery

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/lightmesh/lightmesh/pkg/common/types"
	corediscovery "github.com/lightmesh/lightmesh/pkg/discovery"
	"github.com/lightmesh/lightmesh/pkg/xds"
	"github.com/lightmesh/lightmesh/pkg/xds/cache"

	"github.com/sirupsen/logrus"
)

type ServiceDiscoveryAdapter struct {
	registry   corediscovery.Registry
	xdsServer  *xds.Server
	cache      *cache.SnapshotCache
	logger     *logrus.Entry
	mu         sync.RWMutex
	services   map[string]types.Service
	endpoints  map[string][]types.Endpoint
	policies   map[string]*types.TrafficPolicy
	routes     []types.TrafficRoute
	ctx        context.Context
	cancel     context.CancelFunc
	watcher    corediscovery.Watcher
	eventChan  <-chan *corediscovery.ServiceEvent
}

type AdapterConfig struct {
	Registry  corediscovery.Registry
	XDSServer *xds.Server
	Cache     *cache.SnapshotCache
	Logger    *logrus.Logger
}

func NewServiceDiscoveryAdapter(cfg *AdapterConfig) *ServiceDiscoveryAdapter {
	ctx, cancel := context.WithCancel(context.Background())

	return &ServiceDiscoveryAdapter{
		registry:  cfg.Registry,
		xdsServer: cfg.XDSServer,
		cache:     cfg.Cache,
		logger:    cfg.Logger.WithField("module", "xds-discovery-adapter"),
		services:  make(map[string]types.Service),
		endpoints: make(map[string][]types.Endpoint),
		policies:  make(map[string]*types.TrafficPolicy),
		ctx:       ctx,
		cancel:    cancel,
	}
}

func (a *ServiceDiscoveryAdapter) Start() error {
	a.logger.Info("Starting service discovery adapter")

	if err := a.loadInitialState(); err != nil {
		return fmt.Errorf("failed to load initial state: %v", err)
	}

	watcher, err := a.registry.Watcher()
	if err != nil {
		return fmt.Errorf("failed to create watcher: %v", err)
	}
	a.watcher = watcher

	allServices, err := a.registry.DiscoverAll(a.ctx)
	if err != nil {
		a.logger.Warnf("Failed to discover all services: %v", err)
	} else {
		for serviceName, instances := range allServices {
			a.handleServiceInstances(serviceName, instances)
		}
	}

	eventChan, err := watcher.Watch(a.ctx, "")
	if err != nil {
		return fmt.Errorf("failed to start watching: %v", err)
	}
	a.eventChan = eventChan

	go a.watchEvents()
	go a.periodicRefresh()

	a.logger.Info("Service discovery adapter started successfully")
	return nil
}

func (a *ServiceDiscoveryAdapter) Stop() {
	a.logger.Info("Stopping service discovery adapter")
	a.cancel()

	if a.watcher != nil {
		a.watcher.Stop()
	}

	a.logger.Info("Service discovery adapter stopped")
}

func (a *ServiceDiscoveryAdapter) loadInitialState() error {
	a.logger.Info("Loading initial service discovery state")

	allServices, err := a.registry.DiscoverAll(a.ctx)
	if err != nil {
		return fmt.Errorf("failed to discover all services: %v", err)
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	for serviceName, instances := range allServices {
		a.handleServiceInstancesLocked(serviceName, instances)
	}

	a.logger.Infof("Loaded initial state: %d services", len(a.services))
	return nil
}

func (a *ServiceDiscoveryAdapter) handleServiceInstances(serviceName string, instances []*corediscovery.ServiceInstance) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.handleServiceInstancesLocked(serviceName, instances)
}

func (a *ServiceDiscoveryAdapter) handleServiceInstancesLocked(serviceName string, instances []*corediscovery.ServiceInstance) {
	if len(instances) == 0 {
		delete(a.services, serviceName)
		delete(a.endpoints, serviceName)
		return
	}

	namespace := "default"
	if len(instances) > 0 && instances[0].Metadata != nil {
		if ns, ok := instances[0].Metadata["namespace"]; ok {
			namespace = ns
		}
	}

	service := types.Service{
		Name:      serviceName,
		Namespace: namespace,
		Ports: []types.Port{
			{
				Name:     "http",
				Port:     instances[0].Port,
				Protocol: types.Protocol(instances[0].Protocol),
			},
		},
		Labels:      make(map[string]string),
		Annotations: make(map[string]string),
		CreatedAt:   time.Now(),
		UpdatedAt:   time.Now(),
	}

	if len(instances) > 0 && instances[0].Metadata != nil {
		for k, v := range instances[0].Metadata {
			service.Labels[k] = v
		}
	}

	a.services[serviceName] = service

	var endpoints []types.Endpoint
	for _, inst := range instances {
		healthStatus := types.HealthStatusUnknown
		if inst.Healthy {
			healthStatus = types.HealthStatusHealthy
		} else {
			healthStatus = types.HealthStatusUnhealthy
		}

		weight := inst.Weight
		if weight <= 0 {
			weight = 100
		}

		ep := types.Endpoint{
			Address:      inst.Address,
			Port:         inst.Port,
			HealthStatus: healthStatus,
			Weight:       weight,
			Labels:       inst.Metadata,
			ServiceName:  serviceName,
			Namespace:    namespace,
			LastCheck:    inst.UpdatedAt,
		}
		endpoints = append(endpoints, ep)
	}

	clusterName := fmt.Sprintf("%s.%s", namespace, serviceName)
	a.endpoints[clusterName] = endpoints

	a.logger.Debugf("Updated service %s with %d endpoints", serviceName, len(endpoints))
}

func (a *ServiceDiscoveryAdapter) watchEvents() {
	a.logger.Info("Starting event watch loop")

	for {
		select {
		case <-a.ctx.Done():
			a.logger.Info("Context done, stopping event watch loop")
			return
		case event, ok := <-a.eventChan:
			if !ok {
				a.logger.Info("Event channel closed, restarting watch")
				if err := a.restartWatch(); err != nil {
					a.logger.Errorf("Failed to restart watch: %v", err)
					time.Sleep(5 * time.Second)
					continue
				}
				continue
			}

			a.handleEvent(event)
		}
	}
}

func (a *ServiceDiscoveryAdapter) handleEvent(event *corediscovery.ServiceEvent) {
	a.logger.Infof("Received service event: type=%s, service=%s", event.Type, event.Service)

	a.mu.Lock()
	defer a.mu.Unlock()

	switch event.Type {
	case corediscovery.EventAdd, corediscovery.EventUpdate:
		if event.Instance != nil {
			instances, err := a.registry.Discover(a.ctx, event.Service)
			if err != nil {
				a.logger.Errorf("Failed to discover service %s: %v", event.Service, err)
				return
			}
			a.handleServiceInstancesLocked(event.Service, instances)
		}
	case corediscovery.EventDelete:
		delete(a.services, event.Service)
		for k := range a.endpoints {
			if k == event.Service || k == fmt.Sprintf("default.%s", event.Service) {
				delete(a.endpoints, k)
			}
		}
	}

	a.updateXDSConfiguration()
}

func (a *ServiceDiscoveryAdapter) restartWatch() error {
	a.logger.Info("Restarting service watch")

	watcher, err := a.registry.Watcher()
	if err != nil {
		return fmt.Errorf("failed to create watcher: %v", err)
	}
	a.watcher = watcher

	eventChan, err := watcher.Watch(a.ctx, "")
	if err != nil {
		return fmt.Errorf("failed to start watching: %v", err)
	}
	a.eventChan = eventChan

	a.logger.Info("Service watch restarted successfully")
	return nil
}

func (a *ServiceDiscoveryAdapter) periodicRefresh() {
	a.logger.Info("Starting periodic refresh loop")

	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-a.ctx.Done():
			a.logger.Info("Context done, stopping periodic refresh")
			return
		case <-ticker.C:
			a.refreshAll()
		}
	}
}

func (a *ServiceDiscoveryAdapter) refreshAll() {
	a.logger.Debug("Performing periodic refresh")

	a.mu.Lock()
	defer a.mu.Unlock()

	allServices, err := a.registry.DiscoverAll(a.ctx)
	if err != nil {
		a.logger.Errorf("Failed to discover all services during refresh: %v", err)
		return
	}

	a.services = make(map[string]types.Service)
	a.endpoints = make(map[string][]types.Endpoint)

	for serviceName, instances := range allServices {
		a.handleServiceInstancesLocked(serviceName, instances)
	}

	a.updateXDSConfiguration()
	a.logger.Debugf("Periodic refresh completed: %d services", len(a.services))
}

func (a *ServiceDiscoveryAdapter) updateXDSConfiguration() {
	servicesList := make([]types.Service, 0, len(a.services))
	for _, svc := range a.services {
		servicesList = append(servicesList, svc)
	}

	if len(a.routes) == 0 {
		a.generateDefaultRoutes()
	}

	nodes := a.cache.ListNodes()
	if len(nodes) == 0 {
		nodes = []string{"default"}
	}

	for _, node := range nodes {
		if err := a.xdsServer.UpdateConfiguration(node, servicesList, a.routes, a.endpoints, a.policies); err != nil {
			a.logger.Errorf("Failed to update XDS configuration for node %s: %v", node, err)
		}
	}
}

func (a *ServiceDiscoveryAdapter) generateDefaultRoutes() {
	a.logger.Debug("Generating default routes for services")

	var virtualHosts []types.VirtualHost
	for _, svc := range a.services {
		clusterName := fmt.Sprintf("%s.%s", svc.Namespace, svc.Name)
		vh := types.VirtualHost{
			Name:    fmt.Sprintf("%s-vhost", clusterName),
			Domains: []string{fmt.Sprintf("%s.*", svc.Name), svc.Name},
			Routes: []types.Route{
				{
					Name: fmt.Sprintf("%s-route", clusterName),
					Match: &types.RouteMatch{
						Uri: &types.StringMatch{
							Prefix: "/",
						},
					},
					Routes: []types.WeightedRoute{
						{
							ServiceName: svc.Name,
							Namespace:   svc.Namespace,
							Weight:      100,
						},
					},
					Timeout: 30 * time.Second,
				},
			},
		}
		virtualHosts = append(virtualHosts, vh)
	}

	a.routes = []types.TrafficRoute{
		{
			Name:         "default",
			Namespace:    "default",
			VirtualHosts: virtualHosts,
		},
	}
}

func (a *ServiceDiscoveryAdapter) SetTrafficPolicy(serviceKey string, policy *types.TrafficPolicy) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.policies[serviceKey] = policy
	a.logger.Infof("Set traffic policy for service %s", serviceKey)
	a.updateXDSConfiguration()
}

func (a *ServiceDiscoveryAdapter) SetTrafficRoutes(routes []types.TrafficRoute) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.routes = routes
	a.logger.Infof("Set %d traffic routes", len(routes))
	a.updateXDSConfiguration()
}

func (a *ServiceDiscoveryAdapter) GetServices() []types.Service {
	a.mu.RLock()
	defer a.mu.RUnlock()

	services := make([]types.Service, 0, len(a.services))
	for _, svc := range a.services {
		services = append(services, svc)
	}
	return services
}

func (a *ServiceDiscoveryAdapter) GetEndpoints(clusterName string) ([]types.Endpoint, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()

	eps, ok := a.endpoints[clusterName]
	return eps, ok
}

func (a *ServiceDiscoveryAdapter) GetAllEndpoints() map[string][]types.Endpoint {
	a.mu.RLock()
	defer a.mu.RUnlock()

	result := make(map[string][]types.Endpoint)
	for k, v := range a.endpoints {
		eps := make([]types.Endpoint, len(v))
		copy(eps, v)
		result[k] = eps
	}
	return result
}
