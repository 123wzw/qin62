package traffic

import (
	"net/http"
	"sync"
	"time"

	"github.com/lightmesh/lightmesh/pkg/traffic/circuitbreaker"
	"github.com/lightmesh/lightmesh/pkg/traffic/loadbalancer"
	"github.com/lightmesh/lightmesh/pkg/traffic/ratelimit"
	"github.com/lightmesh/lightmesh/pkg/traffic/router"
)

type Manager struct {
	mu             sync.RWMutex
	loadBalancer   loadbalancer.LoadBalancer
	circuitBreaker *circuitbreaker.CircuitBreaker
	rateLimiter    ratelimit.RateLimiter
	router         router.Router
	faultInjector  *router.FaultInjector
}

type ManagerConfig struct {
	LoadBalancerType string
	Endpoints        []loadbalancer.Endpoint
	CircuitBreaker   *circuitbreaker.Config
	RateLimiterType  string
	RateLimit        int
	RateWindow       interface{}
	RouterType       string
	RouteTargets     []router.RouteTarget
	HeaderRules      []router.HeaderRule
	FaultConfig      *router.FaultConfig
}

func NewManager(config ManagerConfig) *Manager {
	m := &Manager{}

	switch config.LoadBalancerType {
	case "round_robin":
		m.loadBalancer = loadbalancer.NewRoundRobin(config.Endpoints)
	case "weighted_round_robin":
		m.loadBalancer = loadbalancer.NewWeightedRoundRobin(config.Endpoints)
	case "least_conn":
		m.loadBalancer = loadbalancer.NewLeastConn(config.Endpoints)
	case "random":
		fallthrough
	default:
		m.loadBalancer = loadbalancer.NewRandom(config.Endpoints)
	}

	if config.CircuitBreaker != nil {
		m.circuitBreaker = circuitbreaker.NewCircuitBreaker(*config.CircuitBreaker)
	}

	switch config.RateLimiterType {
	case "sliding_window":
		if win, ok := config.RateWindow.(int); ok {
			m.rateLimiter = ratelimit.NewSlidingWindowLimiter(config.RateLimit, time.Duration(win)*time.Second)
		} else {
			m.rateLimiter = ratelimit.NewSlidingWindowLimiter(config.RateLimit, 60*time.Second)
		}
	case "token_bucket":
		fallthrough
	default:
		m.rateLimiter = ratelimit.NewTokenBucket(float64(config.RateLimit), int64(config.RateLimit*2))
	}

	switch config.RouterType {
	case "header":
		m.router = router.NewHeaderRouter(config.RouteTargets, config.HeaderRules)
	case "weighted":
		fallthrough
	default:
		m.router = router.NewWeightedRouter(config.RouteTargets)
	}

	if config.FaultConfig != nil {
		m.faultInjector = router.NewFaultInjector(*config.FaultConfig)
	}

	return m
}

func (m *Manager) HandleRequest(req *http.Request) (*loadbalancer.Endpoint, *router.RouteTarget, error) {
	if m.faultInjector != nil {
		if err := m.faultInjector.Inject(req); err != nil {
			return nil, nil, err
		}
	}

	if !m.rateLimiter.Allow() {
		return nil, nil, ratelimit.ErrRateLimitExceeded
	}

	if m.circuitBreaker != nil && !m.circuitBreaker.Allow() {
		return nil, nil, &trafficError{"circuit breaker is open"}
	}

	var routeTarget *router.RouteTarget
	var err error
	if m.router != nil {
		routeTarget, err = m.router.Route(req)
		if err != nil {
			m.RecordResult(false)
			return nil, nil, err
		}
	}

	endpoint, err := m.loadBalancer.Next()
	if err != nil {
		m.RecordResult(false)
		return nil, nil, err
	}

	return endpoint, routeTarget, nil
}

func (m *Manager) RecordResult(success bool) {
	if m.circuitBreaker != nil {
		m.circuitBreaker.Record(success)
	}
}

func (m *Manager) UpdateEndpoints(endpoints []loadbalancer.Endpoint) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.loadBalancer.UpdateEndpoints(endpoints)
}

func (m *Manager) GetLoadBalancer() loadbalancer.LoadBalancer {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.loadBalancer
}

func (m *Manager) GetCircuitBreaker() *circuitbreaker.CircuitBreaker {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.circuitBreaker
}

func (m *Manager) GetRateLimiter() ratelimit.RateLimiter {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.rateLimiter
}

func (m *Manager) GetRouter() router.Router {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.router
}

func (m *Manager) GetFaultInjector() *router.FaultInjector {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.faultInjector
}

func (m *Manager) SetLoadBalancer(lb loadbalancer.LoadBalancer) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.loadBalancer = lb
}

func (m *Manager) SetCircuitBreaker(cb *circuitbreaker.CircuitBreaker) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.circuitBreaker = cb
}

func (m *Manager) SetRateLimiter(rl ratelimit.RateLimiter) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rateLimiter = rl
}

func (m *Manager) SetRouter(r router.Router) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.router = r
}

func (m *Manager) SetFaultInjector(fi *router.FaultInjector) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.faultInjector = fi
}

func (m *Manager) Reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.circuitBreaker != nil {
		m.circuitBreaker.Reset()
	}
	if m.rateLimiter != nil {
		m.rateLimiter.Reset()
	}
}

type trafficError struct {
	msg string
}

func (e *trafficError) Error() string {
	return e.msg
}
