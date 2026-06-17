package discovery

import (
	"context"
	"sync"
	"time"
)

type ServiceInstance struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	Address   string            `json:"address"`
	Port      int               `json:"port"`
	Protocol  string            `json:"protocol"`
	Version   string            `json:"version"`
	Metadata  map[string]string `json:"metadata"`
	Healthy   bool              `json:"healthy"`
	Weight    int               `json:"weight"`
	Tags      []string          `json:"tags"`
	CreatedAt time.Time         `json:"created_at"`
	UpdatedAt time.Time         `json:"updated_at"`
}

type ServiceHealth struct {
	InstanceID string    `json:"instance_id"`
	Status     string    `json:"status"`
	CheckID    string    `json:"check_id"`
	Output     string    `json:"output"`
	UpdatedAt  time.Time `json:"updated_at"`
}

type EventType string

const (
	EventAdd    EventType = "add"
	EventUpdate EventType = "update"
	EventDelete EventType = "delete"
)

type ServiceEvent struct {
	Type     EventType       `json:"type"`
	Service  string          `json:"service"`
	Instance *ServiceInstance `json:"instance"`
}

type Watcher interface {
	Watch(ctx context.Context, serviceName string) (<-chan *ServiceEvent, error)
	Stop()
}

type Registry interface {
	Register(ctx context.Context, instance *ServiceInstance) error
	Deregister(ctx context.Context, instanceID string) error
	Discover(ctx context.Context, serviceName string) ([]*ServiceInstance, error)
	DiscoverAll(ctx context.Context) (map[string][]*ServiceInstance, error)
	HealthCheck(ctx context.Context, instanceID string) (*ServiceHealth, error)
	Watcher() (Watcher, error)
	Close() error
}

type RegistryConfig struct {
	Type    string                 `json:"type"`
	Address string                 `json:"address"`
	Options map[string]interface{} `json:"options"`
}

var (
	registryMu sync.RWMutex
	registers  = make(map[string]func(*RegistryConfig) (Registry, error))
)

func Register(name string, fn func(*RegistryConfig) (Registry, error)) {
	registryMu.Lock()
	defer registryMu.Unlock()
	registers[name] = fn
}

func NewRegistry(cfg *RegistryConfig) (Registry, error) {
	registryMu.RLock()
	fn, ok := registers[cfg.Type]
	registryMu.RUnlock()
	if !ok {
		return nil, &ErrRegistryNotFound{Type: cfg.Type}
	}
	return fn(cfg)
}

type ErrRegistryNotFound struct {
	Type string
}

func (e *ErrRegistryNotFound) Error() string {
	return "discovery: registry not found for type: " + e.Type
}

type ErrServiceNotFound struct {
	Name string
}

func (e *ErrServiceNotFound) Error() string {
	return "discovery: service not found: " + e.Name
}

type ErrInstanceNotFound struct {
	ID string
}

func (e *ErrInstanceNotFound) Error() string {
	return "discovery: instance not found: " + e.ID
}
