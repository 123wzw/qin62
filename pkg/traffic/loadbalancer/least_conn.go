package loadbalancer

import (
	"sync"
	"sync/atomic"
)

type LeastConn struct {
	BaseLoadBalancer
	connections []*int64
}

func NewLeastConn(endpoints []Endpoint) *LeastConn {
	lc := &LeastConn{}
	lc.UpdateEndpoints(endpoints)
	return lc
}

func (lc *LeastConn) UpdateEndpoints(endpoints []Endpoint) {
	lc.BaseLoadBalancer.UpdateEndpoints(endpoints)

	lc.mu.Lock()
	defer lc.mu.Unlock()

	lc.connections = make([]*int64, len(endpoints))
	for i := range endpoints {
		var c int64
		lc.connections[i] = &c
	}
}

func (lc *LeastConn) Next() (*Endpoint, error) {
	lc.mu.RLock()
	defer lc.mu.RUnlock()

	if len(lc.endpoints) == 0 {
		return nil, ErrNoAvailableEndpoint
	}

	minIdx := 0
	minConn := atomic.LoadInt64(lc.connections[0])

	for i := 1; i < len(lc.endpoints); i++ {
		conn := atomic.LoadInt64(lc.connections[i])
		if conn < minConn {
			minConn = conn
			minIdx = i
		}
	}

	atomic.AddInt64(lc.connections[minIdx], 1)
	return &lc.endpoints[minIdx], nil
}

func (lc *LeastConn) Release(addr string) {
	lc.mu.RLock()
	defer lc.mu.RUnlock()

	for i, ep := range lc.endpoints {
		if ep.Addr == addr {
			atomic.AddInt64(lc.connections[i], -1)
			return
		}
	}
}
