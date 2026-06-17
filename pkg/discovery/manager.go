package discovery

import (
	"context"
	"fmt"
	"sync"
)

type Manager struct {
	mu            sync.RWMutex
	registries    map[string]Registry
	defaultName   string
	watcherMux    sync.RWMutex
	watchers      map[string]Watcher
	serviceWatch  map[string][]*serviceWatchContext
	eventCh       chan *ServiceEvent
	stopCh        chan struct{}
	once          sync.Once
}

type serviceWatchContext struct {
	serviceName string
	eventCh     chan *ServiceEvent
}

func NewManager() *Manager {
	m := &Manager{
		registries:   make(map[string]Registry),
		watchers:     make(map[string]Watcher),
		serviceWatch: make(map[string][]*serviceWatchContext),
		eventCh:      make(chan *ServiceEvent, 1000),
		stopCh:       make(chan struct{}),
	}

	go m.dispatchEvents()
	return m
}

func (m *Manager) AddRegistry(name string, registry Registry, isDefault bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if name == "" {
		return fmt.Errorf("discovery: registry name is required")
	}

	if _, exists := m.registries[name]; exists {
		return fmt.Errorf("discovery: registry %s already exists", name)
	}

	m.registries[name] = registry

	if isDefault || m.defaultName == "" {
		m.defaultName = name
	}

	return nil
}

func (m *Manager) RemoveRegistry(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	registry, exists := m.registries[name]
	if !exists {
		return fmt.Errorf("discovery: registry %s not found", name)
	}

	if err := registry.Close(); err != nil {
		return fmt.Errorf("discovery: close registry %s failed: %w", name, err)
	}

	delete(m.registries, name)

	if m.defaultName == name {
		for n := range m.registries {
			m.defaultName = n
			break
		}
	}

	m.watcherMux.Lock()
	delete(m.watchers, name)
	m.watcherMux.Unlock()

	return nil
}

func (m *Manager) GetRegistry(name string) (Registry, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if name == "" {
		name = m.defaultName
	}

	registry, exists := m.registries[name]
	if !exists {
		return nil, fmt.Errorf("discovery: registry %s not found", name)
	}

	return registry, nil
}

func (m *Manager) SetDefault(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.registries[name]; !exists {
		return fmt.Errorf("discovery: registry %s not found", name)
	}

	m.defaultName = name
	return nil
}

func (m *Manager) Register(ctx context.Context, instance *ServiceInstance, registryName string) error {
	registry, err := m.GetRegistry(registryName)
	if err != nil {
		return err
	}
	return registry.Register(ctx, instance)
}

func (m *Manager) Deregister(ctx context.Context, instanceID string, registryName string) error {
	registry, err := m.GetRegistry(registryName)
	if err != nil {
		return err
	}
	return registry.Deregister(ctx, instanceID)
}

func (m *Manager) Discover(ctx context.Context, serviceName string, registryName string) ([]*ServiceInstance, error) {
	registry, err := m.GetRegistry(registryName)
	if err != nil {
		return nil, err
	}
	return registry.Discover(ctx, serviceName)
}

func (m *Manager) DiscoverAll(ctx context.Context, registryName string) (map[string][]*ServiceInstance, error) {
	registry, err := m.GetRegistry(registryName)
	if err != nil {
		return nil, err
	}
	return registry.DiscoverAll(ctx)
}

func (m *Manager) DiscoverAllRegistries(ctx context.Context) (map[string]map[string][]*ServiceInstance, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	result := make(map[string]map[string][]*ServiceInstance)
	for name, registry := range m.registries {
		services, err := registry.DiscoverAll(ctx)
		if err != nil {
			return nil, fmt.Errorf("discovery: discover all from %s failed: %w", name, err)
		}
		result[name] = services
	}
	return result, nil
}

func (m *Manager) HealthCheck(ctx context.Context, instanceID string, registryName string) (*ServiceHealth, error) {
	registry, err := m.GetRegistry(registryName)
	if err != nil {
		return nil, err
	}
	return registry.HealthCheck(ctx, instanceID)
}

func (m *Manager) Watch(ctx context.Context, serviceName string, registryName string) (<-chan *ServiceEvent, error) {
	registry, err := m.GetRegistry(registryName)
	if err != nil {
		return nil, err
	}

	m.watcherMux.Lock()
	watcher, exists := m.watchers[registryName]
	if !exists {
		watcher, err = registry.Watcher()
		if err != nil {
			m.watcherMux.Unlock()
			return nil, fmt.Errorf("discovery: get watcher from %s failed: %w", registryName, err)
		}
		m.watchers[registryName] = watcher
	}
	m.watcherMux.Unlock()

	eventCh, err := watcher.Watch(ctx, serviceName)
	if err != nil {
		return nil, err
	}

	proxyCh := make(chan *ServiceEvent, 100)
	go m.forwardEvents(eventCh, proxyCh)

	return proxyCh, nil
}

func (m *Manager) WatchAllRegistries(ctx context.Context, serviceName string) (<-chan *ServiceEvent, error) {
	m.mu.RLock()
	registryNames := make([]string, 0, len(m.registries))
	for name := range m.registries {
		registryNames = append(registryNames, name)
	}
	m.mu.RUnlock()

	proxyCh := make(chan *ServiceEvent, 100)

	var wg sync.WaitGroup
	for _, name := range registryNames {
		wg.Add(1)
		go func(regName string) {
			defer wg.Done()
			eventCh, err := m.Watch(ctx, serviceName, regName)
			if err != nil {
				return
			}
			for event := range eventCh {
				select {
				case proxyCh <- event:
				case <-ctx.Done():
					return
				}
			}
		}(name)
	}

	go func() {
		wg.Wait()
		close(proxyCh)
	}()

	return proxyCh, nil
}

func (m *Manager) forwardEvents(src <-chan *ServiceEvent, dst chan<- *ServiceEvent) {
	for event := range src {
		select {
		case dst <- event:
		case <-m.stopCh:
			return
		}
	}
	close(dst)
}

func (m *Manager) dispatchEvents() {
	for {
		select {
		case event := <-m.eventCh:
			m.dispatch(event)
		case <-m.stopCh:
			return
		}
	}
}

func (m *Manager) dispatch(event *ServiceEvent) {
	m.watcherMux.RLock()
	defer m.watcherMux.RUnlock()

	watches, ok := m.serviceWatch[event.Service]
	if !ok {
		return
	}

	for _, wc := range watches {
		select {
		case wc.eventCh <- event:
		default:
		}
	}
}

func (m *Manager) Close() error {
	m.once.Do(func() {
		close(m.stopCh)

		m.mu.Lock()
		defer m.mu.Unlock()

		for name, registry := range m.registries {
			_ = registry.Close()
			delete(m.registries, name)
		}

		m.watcherMux.Lock()
		defer m.watcherMux.Unlock()

		for _, watcher := range m.watchers {
			watcher.Stop()
		}
		m.watchers = make(map[string]Watcher)

		for _, watches := range m.serviceWatch {
			for _, wc := range watches {
				close(wc.eventCh)
			}
		}
		m.serviceWatch = make(map[string][]*serviceWatchContext)
	})

	return nil
}

func (m *Manager) ListRegistries() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()

	names := make([]string, 0, len(m.registries))
	for name := range m.registries {
		names = append(names, name)
	}
	return names
}

func (m *Manager) DefaultRegistry() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.defaultName
}
