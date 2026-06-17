package loadbalancer

import "sync"

type Endpoint struct {
	Addr   string
	Weight int
	Tags   map[string]string
}

type LoadBalancer interface {
	Next() (*Endpoint, error)
	UpdateEndpoints(endpoints []Endpoint)
	GetEndpoints() []Endpoint
}

type BaseLoadBalancer struct {
	mu        sync.RWMutex
	endpoints []Endpoint
}

func (b *BaseLoadBalancer) UpdateEndpoints(endpoints []Endpoint) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.endpoints = make([]Endpoint, len(endpoints))
	copy(b.endpoints, endpoints)
}

func (b *BaseLoadBalancer) GetEndpoints() []Endpoint {
	b.mu.RLock()
	defer b.mu.RUnlock()
	result := make([]Endpoint, len(b.endpoints))
	copy(result, b.endpoints)
	return result
}

var ErrNoAvailableEndpoint = &lbError{"no available endpoint"}

type lbError struct {
	msg string
}

func (e *lbError) Error() string {
	return e.msg
}
