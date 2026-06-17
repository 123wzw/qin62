package loadbalancer

import (
	"sync"
)

type WeightedRoundRobin struct {
	BaseLoadBalancer
	mu       sync.Mutex
	weights  []int
	current  int
	maxWeight int
	gcdWeight int
}

func NewWeightedRoundRobin(endpoints []Endpoint) *WeightedRoundRobin {
	wrr := &WeightedRoundRobin{}
	wrr.UpdateEndpoints(endpoints)
	return wrr
}

func (wrr *WeightedRoundRobin) UpdateEndpoints(endpoints []Endpoint) {
	wrr.BaseLoadBalancer.UpdateEndpoints(endpoints)

	wrr.mu.Lock()
	defer wrr.mu.Unlock()

	wrr.weights = make([]int, len(endpoints))
	wrr.maxWeight = 0
	wrr.gcdWeight = 0
	wrr.current = -1

	for i, ep := range endpoints {
		wrr.weights[i] = ep.Weight
		if ep.Weight > wrr.maxWeight {
			wrr.maxWeight = ep.Weight
		}
		wrr.gcdWeight = gcd(wrr.gcdWeight, ep.Weight)
	}

	if wrr.gcdWeight == 0 {
		wrr.gcdWeight = 1
	}
}

func (wrr *WeightedRoundRobin) Next() (*Endpoint, error) {
	wrr.mu.Lock()
	defer wrr.mu.Unlock()

	if len(wrr.endpoints) == 0 {
		return nil, ErrNoAvailableEndpoint
	}

	for {
		wrr.current = (wrr.current + 1) % len(wrr.endpoints)
		if wrr.current == 0 {
			wrr.maxWeight -= wrr.gcdWeight
			if wrr.maxWeight <= 0 {
				wrr.maxWeight = 0
				for _, w := range wrr.weights {
					wrr.maxWeight = gcd(wrr.maxWeight, w)
				}
				if wrr.maxWeight == 0 {
					wrr.maxWeight = 1
				}
			}
		}
		if wrr.weights[wrr.current] >= wrr.maxWeight {
			return &wrr.endpoints[wrr.current], nil
		}
	}
}

func gcd(a, b int) int {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}
