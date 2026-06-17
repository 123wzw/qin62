package router

import (
	"errors"
	"math/rand"
	"net/http"
	"sync"
	"time"
)

type FaultConfig struct {
	DelayPercent    float64
	DelayDuration   time.Duration
	ErrorPercent    float64
	ErrorMessage    string
}

type FaultInjector struct {
	mu      sync.RWMutex
	config  FaultConfig
	r       *rand.Rand
	randMu  sync.Mutex
}

func NewFaultInjector(config FaultConfig) *FaultInjector {
	return &FaultInjector{
		config: config,
		r:      rand.New(rand.NewSource(time.Now().UnixNano())),
	}
}

func (fi *FaultInjector) UpdateConfig(config FaultConfig) {
	fi.mu.Lock()
	defer fi.mu.Unlock()
	fi.config = config
}

func (fi *FaultInjector) GetConfig() FaultConfig {
	fi.mu.RLock()
	defer fi.mu.RUnlock()
	return fi.config
}

func (fi *FaultInjector) Inject(req *http.Request) error {
	fi.mu.RLock()
	config := fi.config
	fi.mu.RUnlock()

	fi.randMu.Lock()
	r := fi.r.Float64()
	fi.randMu.Unlock()

	if config.DelayPercent > 0 && r < config.DelayPercent {
		select {
		case <-time.After(config.DelayDuration):
		case <-req.Context().Done():
			return req.Context().Err()
		}
	}

	fi.randMu.Lock()
	r = fi.r.Float64()
	fi.randMu.Unlock()

	if config.ErrorPercent > 0 && r < config.ErrorPercent {
		if config.ErrorMessage != "" {
			return errors.New(config.ErrorMessage)
		}
		return errors.New("injected fault error")
	}

	return nil
}
