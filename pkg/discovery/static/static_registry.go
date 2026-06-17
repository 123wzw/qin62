package static

import (
	"context"
	"fmt"
	"os"
	"sync"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/lightmesh/lightmesh/pkg/discovery"
)

type StaticRegistry struct {
	config    *discovery.RegistryConfig
	mu        sync.RWMutex
	services  map[string][]*discovery.ServiceInstance
	watcher   *StaticWatcher
	configPath string
}

type StaticConfig struct {
	Services []*StaticServiceConfig `yaml:"services"`
}

type StaticServiceConfig struct {
	Name     string                `yaml:"name"`
	Protocol string                `yaml:"protocol"`
	Version  string                `yaml:"version"`
	Instances []*StaticInstanceConfig `yaml:"instances"`
}

type StaticInstanceConfig struct {
	ID       string            `yaml:"id"`
	Address  string            `yaml:"address"`
	Port     int               `yaml:"port"`
	Weight   int               `yaml:"weight"`
	Healthy  bool              `yaml:"healthy"`
	Metadata map[string]string `yaml:"metadata"`
	Tags     []string          `yaml:"tags"`
}

type StaticWatcher struct {
	mu       sync.RWMutex
	watches  map[string]*staticWatchContext
	stopCh   chan struct{}
	once     sync.Once
	registry *StaticRegistry
}

type staticWatchContext struct {
	serviceName string
	eventCh     chan *discovery.ServiceEvent
	ctx         context.Context
	cancel      context.CancelFunc
}

func init() {
	discovery.Register("static", NewStaticRegistry)
}

func NewStaticRegistry(cfg *discovery.RegistryConfig) (discovery.Registry, error) {
	r := &StaticRegistry{
		config:   cfg,
		services: make(map[string][]*discovery.ServiceInstance),
	}

	if cfg.Options != nil {
		if v, ok := cfg.Options["config_path"].(string); ok {
			r.configPath = v
			if err := r.loadConfig(); err != nil {
				return nil, fmt.Errorf("static: load config failed: %w", err)
			}
		}
	}

	return r, nil
}

func (r *StaticRegistry) loadConfig() error {
	if r.configPath == "" {
		return fmt.Errorf("static: config path not set")
	}

	data, err := os.ReadFile(r.configPath)
	if err != nil {
		return fmt.Errorf("static: read config file failed: %w", err)
	}

	var cfg StaticConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return fmt.Errorf("static: parse config failed: %w", err)
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	for _, svc := range cfg.Services {
		instances := make([]*discovery.ServiceInstance, 0, len(svc.Instances))
		for _, inst := range svc.Instances {
			id := inst.ID
			if id == "" {
				id = fmt.Sprintf("%s-%s-%d", svc.Name, inst.Address, inst.Port)
			}

			weight := inst.Weight
			if weight <= 0 {
				weight = 100
			}

			instance := &discovery.ServiceInstance{
				ID:        id,
				Name:      svc.Name,
				Address:   inst.Address,
				Port:      inst.Port,
				Protocol:  svc.Protocol,
				Version:   svc.Version,
				Metadata:  inst.Metadata,
				Healthy:   inst.Healthy,
				Weight:    weight,
				Tags:      inst.Tags,
				CreatedAt: time.Now(),
				UpdatedAt: time.Now(),
			}
			instances = append(instances, instance)
		}
		r.services[svc.Name] = instances
	}

	return nil
}

func (r *StaticRegistry) Register(ctx context.Context, instance *discovery.ServiceInstance) error {
	if instance.ID == "" {
		instance.ID = fmt.Sprintf("%s-%s-%d", instance.Name, instance.Address, instance.Port)
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	for i, inst := range r.services[instance.Name] {
		if inst.ID == instance.ID {
			r.services[instance.Name][i] = instance
			return nil
		}
	}

	r.services[instance.Name] = append(r.services[instance.Name], instance)
	return nil
}

func (r *StaticRegistry) Deregister(ctx context.Context, instanceID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	for svcName, instances := range r.services {
		for i, inst := range instances {
			if inst.ID == instanceID {
				r.services[svcName] = append(instances[:i], instances[i+1:]...)
				return nil
			}
		}
	}

	return &discovery.ErrInstanceNotFound{ID: instanceID}
}

func (r *StaticRegistry) Discover(ctx context.Context, serviceName string) ([]*discovery.ServiceInstance, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	instances, ok := r.services[serviceName]
	if !ok || len(instances) == 0 {
		return nil, &discovery.ErrServiceNotFound{Name: serviceName}
	}

	result := make([]*discovery.ServiceInstance, len(instances))
	copy(result, instances)
	return result, nil
}

func (r *StaticRegistry) DiscoverAll(ctx context.Context) (map[string][]*discovery.ServiceInstance, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	result := make(map[string][]*discovery.ServiceInstance)
	for name, instances := range r.services {
		result[name] = make([]*discovery.ServiceInstance, len(instances))
		copy(result[name], instances)
	}
	return result, nil
}

func (r *StaticRegistry) HealthCheck(ctx context.Context, instanceID string) (*discovery.ServiceHealth, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	for _, instances := range r.services {
		for _, inst := range instances {
			if inst.ID == instanceID {
				status := "passing"
				if !inst.Healthy {
					status = "critical"
				}
				return &discovery.ServiceHealth{
					InstanceID: instanceID,
					Status:     status,
					CheckID:    "static-health",
					Output:     fmt.Sprintf("Static instance healthy: %v", inst.Healthy),
					UpdatedAt:  time.Now(),
				}, nil
			}
		}
	}

	return nil, &discovery.ErrInstanceNotFound{ID: instanceID}
}

func (r *StaticRegistry) Watcher() (discovery.Watcher, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.watcher == nil {
		r.watcher = NewStaticWatcher(r)
	}
	return r.watcher, nil
}

func (r *StaticRegistry) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.watcher != nil {
		r.watcher.Stop()
	}
	return nil
}

func NewStaticWatcher(registry *StaticRegistry) *StaticWatcher {
	return &StaticWatcher{
		registry: registry,
		watches:  make(map[string]*staticWatchContext),
		stopCh:   make(chan struct{}),
	}
}

func (w *StaticWatcher) Watch(ctx context.Context, serviceName string) (<-chan *discovery.ServiceEvent, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if wc, ok := w.watches[serviceName]; ok {
		return wc.eventCh, nil
	}

	eventCh := make(chan *discovery.ServiceEvent, 100)
	ctx, cancel := context.WithCancel(ctx)

	wc := &staticWatchContext{
		serviceName: serviceName,
		eventCh:     eventCh,
		ctx:         ctx,
		cancel:      cancel,
	}

	w.watches[serviceName] = wc

	w.sendExistingEvents(serviceName, eventCh)

	return eventCh, nil
}

func (w *StaticWatcher) Stop() {
	w.once.Do(func() {
		close(w.stopCh)

		w.mu.Lock()
		defer w.mu.Unlock()

		for _, wc := range w.watches {
			wc.cancel()
			close(wc.eventCh)
		}
		w.watches = make(map[string]*staticWatchContext)
	})
}

func (w *StaticWatcher) sendExistingEvents(serviceName string, eventCh chan *discovery.ServiceEvent) {
	w.registry.mu.RLock()
	defer w.registry.mu.RUnlock()

	instances, ok := w.registry.services[serviceName]
	if !ok {
		return
	}

	for _, instance := range instances {
		event := &discovery.ServiceEvent{
			Type:     discovery.EventAdd,
			Service:  serviceName,
			Instance: instance,
		}
		select {
		case eventCh <- event:
		default:
		}
	}
}

func (w *StaticWatcher) Notify(event *discovery.ServiceEvent) {
	w.mu.RLock()
	wc, ok := w.watches[event.Service]
	w.mu.RUnlock()

	if !ok {
		return
	}

	select {
	case wc.eventCh <- event:
	case <-wc.ctx.Done():
	case <-w.stopCh:
	}
}
