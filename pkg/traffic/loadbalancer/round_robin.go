package loadbalancer

import (
	"sync/atomic"
)

type RoundRobin struct {
	BaseLoadBalancer
	index uint64
}

func NewRoundRobin(endpoints []Endpoint) *RoundRobin {
	rr := &RoundRobin{}
	rr.UpdateEndpoints(endpoints)
	return rr
}

func (rr *RoundRobin) Next() (*Endpoint, error) {
	rr.mu.RLock()
	defer rr.mu.RUnlock()

	if len(rr.endpoints) == 0 {
		return nil, ErrNoAvailableEndpoint
	}

	n := atomic.AddUint64(&rr.index, 1)
	idx := (int(n) - 1) % len(rr.endpoints)
	return &rr.endpoints[idx], nil
}
