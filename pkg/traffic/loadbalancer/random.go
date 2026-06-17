package loadbalancer

import (
	"math/rand"
	"sync"
	"time"
)

type Random struct {
	BaseLoadBalancer
	r  *rand.Rand
	mu sync.Mutex
}

func NewRandom(endpoints []Endpoint) *Random {
	r := &Random{
		r: rand.New(rand.NewSource(time.Now().UnixNano())),
	}
	r.UpdateEndpoints(endpoints)
	return r
}

func (r *Random) Next() (*Endpoint, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	if len(r.endpoints) == 0 {
		return nil, ErrNoAvailableEndpoint
	}

	r.mu.Lock()
	idx := r.r.Intn(len(r.endpoints))
	r.mu.Unlock()

	return &r.endpoints[idx], nil
}
