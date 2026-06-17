package router

import (
	"net/http"
	"sync"
)

type RouteTarget struct {
	Addr   string
	Weight int
	Tags   map[string]string
}

type Router interface {
	Route(req *http.Request) (*RouteTarget, error)
	AddTarget(target RouteTarget)
	RemoveTarget(addr string)
	GetTargets() []RouteTarget
}

type BaseRouter struct {
	mu      sync.RWMutex
	targets []RouteTarget
}

func (b *BaseRouter) AddTarget(target RouteTarget) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i, t := range b.targets {
		if t.Addr == target.Addr {
			b.targets[i] = target
			return
		}
	}
	b.targets = append(b.targets, target)
}

func (b *BaseRouter) RemoveTarget(addr string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i, t := range b.targets {
		if t.Addr == addr {
			b.targets = append(b.targets[:i], b.targets[i+1:]...)
			return
		}
	}
}

func (b *BaseRouter) GetTargets() []RouteTarget {
	b.mu.RLock()
	defer b.mu.RUnlock()
	result := make([]RouteTarget, len(b.targets))
	copy(result, b.targets)
	return result
}

var ErrNoRoute = &routerError{"no route found"}

type routerError struct {
	msg string
}

func (e *routerError) Error() string {
	return e.msg
}
