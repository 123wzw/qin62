package consul

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/hashicorp/consul/api"
	"github.com/lightmesh/lightmesh/pkg/discovery"
)

const (
	defaultCheckInterval = "10s"
	defaultCheckTimeout  = "5s"
	defaultDeregisterTTL = "30s"
)

type ConsulRegistry struct {
	client    *api.Client
	config    *discovery.RegistryConfig
	mu        sync.RWMutex
	instances map[string]string
	watcher   *ConsulWatcher
}

func init() {
	discovery.Register("consul", NewConsulRegistry)
}

func NewConsulRegistry(cfg *discovery.RegistryConfig) (discovery.Registry, error) {
	consulConfig := api.DefaultConfig()
	if cfg.Address != "" {
		consulConfig.Address = cfg.Address
	}

	if cfg.Options != nil {
		if v, ok := cfg.Options["scheme"].(string); ok {
			consulConfig.Scheme = v
		}
		if v, ok := cfg.Options["datacenter"].(string); ok {
			consulConfig.Datacenter = v
		}
		if v, ok := cfg.Options["token"].(string); ok {
			consulConfig.Token = v
		}
	}

	client, err := api.NewClient(consulConfig)
	if err != nil {
		return nil, fmt.Errorf("consul: create client failed: %w", err)
	}

	r := &ConsulRegistry{
		client:    client,
		config:    cfg,
		instances: make(map[string]string),
	}

	return r, nil
}

func (r *ConsulRegistry) Register(ctx context.Context, instance *discovery.ServiceInstance) error {
	if instance.ID == "" {
		instance.ID = fmt.Sprintf("%s-%s-%d", instance.Name, instance.Address, instance.Port)
	}

	check := r.buildHealthCheck(instance)

	registration := &api.AgentServiceRegistration{
		ID:      instance.ID,
		Name:    instance.Name,
		Address: instance.Address,
		Port:    instance.Port,
		Tags:    instance.Tags,
		Meta:    instance.Metadata,
		Check:   check,
	}

	if instance.Weight > 0 {
		registration.Weights = &api.AgentWeights{
			Passing: instance.Weight,
			Warning: 1,
		}
	}

	if err := r.client.Agent().ServiceRegisterOpts(registration, api.ServiceRegisterOptsWithContext(ctx)); err != nil {
		return fmt.Errorf("consul: register service failed: %w", err)
	}

	r.mu.Lock()
	r.instances[instance.ID] = instance.Name
	r.mu.Unlock()

	return nil
}

func (r *ConsulRegistry) Deregister(ctx context.Context, instanceID string) error {
	if err := r.client.Agent().ServiceDeregisterOpts(instanceID, api.ServiceDeregisterOptsWithContext(ctx)); err != nil {
		return fmt.Errorf("consul: deregister service failed: %w", err)
	}

	r.mu.Lock()
	delete(r.instances, instanceID)
	r.mu.Unlock()

	return nil
}

func (r *ConsulRegistry) Discover(ctx context.Context, serviceName string) ([]*discovery.ServiceInstance, error) {
	opts := api.QueryOptions{WithContext: ctx}
	services, _, err := r.client.Health().Service(serviceName, "", true, &opts)
	if err != nil {
		return nil, fmt.Errorf("consul: discover service failed: %w", err)
	}

	if len(services) == 0 {
		return nil, &discovery.ErrServiceNotFound{Name: serviceName}
	}

	instances := make([]*discovery.ServiceInstance, 0, len(services))
	for _, s := range services {
		instance := r.toServiceInstance(s.Service, s.Checks)
		instances = append(instances, instance)
	}

	return instances, nil
}

func (r *ConsulRegistry) DiscoverAll(ctx context.Context) (map[string][]*discovery.ServiceInstance, error) {
	opts := api.QueryOptions{WithContext: ctx}
	services, _, err := r.client.Agent().ServicesWithFilterOpts("", &opts)
	if err != nil {
		return nil, fmt.Errorf("consul: discover all services failed: %w", err)
	}

	result := make(map[string][]*discovery.ServiceInstance)
	for _, s := range services {
		instance := &discovery.ServiceInstance{
			ID:        s.ID,
			Name:      s.Service,
			Address:   s.Address,
			Port:      s.Port,
			Tags:      s.Tags,
			Metadata:  s.Meta,
			Weight:    s.Weights.Passing,
			Healthy:   true,
			CreatedAt: time.Now(),
			UpdatedAt: time.Now(),
		}
		result[s.Service] = append(result[s.Service], instance)
	}

	return result, nil
}

func (r *ConsulRegistry) HealthCheck(ctx context.Context, instanceID string) (*discovery.ServiceHealth, error) {
	opts := api.QueryOptions{WithContext: ctx}
	checks, _, err := r.client.Health().Checks(instanceID, &opts)
	if err != nil {
		return nil, fmt.Errorf("consul: health check failed: %w", err)
	}

	if len(checks) == 0 {
		return nil, &discovery.ErrInstanceNotFound{ID: instanceID}
	}

	for _, c := range checks {
		if c.ServiceID == instanceID {
			return &discovery.ServiceHealth{
				InstanceID: instanceID,
				Status:     c.Status,
				CheckID:    c.CheckID,
				Output:     c.Output,
				UpdatedAt:  c.ModifyIndexToTime(),
			}, nil
		}
	}

	return nil, &discovery.ErrInstanceNotFound{ID: instanceID}
}

func (r *ConsulRegistry) Watcher() (discovery.Watcher, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.watcher == nil {
		r.watcher = NewConsulWatcher(r.client)
	}
	return r.watcher, nil
}

func (r *ConsulRegistry) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()

	ctx := context.Background()
	for instanceID := range r.instances {
		_ = r.Deregister(ctx, instanceID)
	}

	if r.watcher != nil {
		r.watcher.Stop()
	}

	return nil
}

func (r *ConsulRegistry) buildHealthCheck(instance *discovery.ServiceInstance) *api.AgentServiceCheck {
	var check *api.AgentServiceCheck

	if instance.Protocol == "http" || instance.Protocol == "https" {
		check = &api.AgentServiceCheck{
			HTTP:     fmt.Sprintf("%s://%s:%d/health", instance.Protocol, instance.Address, instance.Port),
			Interval: defaultCheckInterval,
			Timeout:  defaultCheckTimeout,
		}
	} else if instance.Protocol == "grpc" {
		check = &api.AgentServiceCheck{
			GRPC:     fmt.Sprintf("%s:%d", instance.Address, instance.Port),
			Interval: defaultCheckInterval,
			Timeout:  defaultCheckTimeout,
		}
	} else if instance.Protocol == "tcp" {
		check = &api.AgentServiceCheck{
			TCP:      fmt.Sprintf("%s:%d", instance.Address, instance.Port),
			Interval: defaultCheckInterval,
			Timeout:  defaultCheckTimeout,
		}
	} else {
		check = &api.AgentServiceCheck{
			TTL: defaultDeregisterTTL,
		}
	}

	check.DeregisterCriticalServiceAfter = defaultDeregisterTTL
	return check
}

func (r *ConsulRegistry) toServiceInstance(s *api.AgentService, checks api.HealthChecks) *discovery.ServiceInstance {
	healthy := true
	for _, c := range checks {
		if c.ServiceID == s.ID && c.Status != api.HealthPassing {
			healthy = false
			break
		}
	}

	return &discovery.ServiceInstance{
		ID:        s.ID,
		Name:      s.Service,
		Address:   s.Address,
		Port:      s.Port,
		Tags:      s.Tags,
		Metadata:  s.Meta,
		Healthy:   healthy,
		Weight:    s.Weights.Passing,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
}
