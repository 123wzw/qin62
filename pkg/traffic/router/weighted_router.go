package router

import (
	"math/rand"
	"net/http"
	"sync"
	"time"
)

type WeightedRouter struct {
	BaseRouter
	r  *rand.Rand
	mu sync.Mutex
}

func NewWeightedRouter(targets []RouteTarget) *WeightedRouter {
	wr := &WeightedRouter{
		r: rand.New(rand.NewSource(time.Now().UnixNano())),
	}
	for _, t := range targets {
		wr.AddTarget(t)
	}
	return wr
}

func (wr *WeightedRouter) Route(req *http.Request) (*RouteTarget, error) {
	wr.mu.RLock()
	defer wr.mu.RUnlock()

	if len(wr.targets) == 0 {
		return nil, ErrNoRoute
	}

	totalWeight := 0
	for _, t := range wr.targets {
		if t.Weight <= 0 {
			totalWeight += 1
		} else {
			totalWeight += t.Weight
		}
	}

	if totalWeight <= 0 {
		return &wr.targets[0], nil
	}

	wr.mu.Lock()
	r := wr.r.Intn(totalWeight)
	wr.mu.Unlock()

	accumulated := 0
	for _, t := range wr.targets {
		w := t.Weight
		if w <= 0 {
			w = 1
		}
		accumulated += w
		if r < accumulated {
			return &t, nil
		}
	}

	return &wr.targets[len(wr.targets)-1], nil
}
