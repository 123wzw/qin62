package circuitbreaker

import (
	"errors"
	"sync"
	"time"
)

var (
	ErrCircuitOpen   = errors.New("circuit breaker is open")
	ErrTooManyRequests = errors.New("too many requests in half-open state")
)

type State int

const (
	StateClosed State = iota
	StateOpen
	StateHalfOpen
)

func (s State) String() string {
	switch s {
	case StateClosed:
		return "closed"
	case StateOpen:
		return "open"
	case StateHalfOpen:
		return "half-open"
	default:
		return "unknown"
	}
}

type StateChangeListener func(oldState, newState State)

type Config struct {
	ErrorThreshold    float64
	MinRequests       int
	WindowSize        time.Duration
	Timeout           time.Duration
	HalfOpenMaxCalls  int
	HalfOpenSuccesses int
	SuccessThreshold  int
}

var DefaultConfig = Config{
	ErrorThreshold:    0.2,
	MinRequests:       20,
	WindowSize:        60 * time.Second,
	Timeout:           30 * time.Second,
	HalfOpenMaxCalls:  10,
	HalfOpenSuccesses: 5,
	SuccessThreshold:  5,
}

type windowBucket struct {
	success int64
	failure int64
}

type metrics struct {
	TotalSuccess int64
	TotalFailure int64
	ErrorRate    float64
}

type CircuitBreaker struct {
	mu                  sync.RWMutex
	state               State
	config              Config
	window              []windowBucket
	bucketCount         int
	bucketSize          time.Duration
	lastBucket          int
	lastTime            time.Time
	openTime            time.Time
	halfOpenCnt         int
	halfOpenSuccessCnt  int
	halfOpenFailureCnt  int
	listeners           []StateChangeListener
	name                string
}

func NewCircuitBreaker(config Config) *CircuitBreaker {
	if config.ErrorThreshold <= 0 || config.ErrorThreshold > 1 {
		config.ErrorThreshold = DefaultConfig.ErrorThreshold
	}
	if config.MinRequests <= 0 {
		config.MinRequests = DefaultConfig.MinRequests
	}
	if config.WindowSize <= 0 {
		config.WindowSize = DefaultConfig.WindowSize
	}
	if config.Timeout <= 0 {
		config.Timeout = DefaultConfig.Timeout
	}
	if config.HalfOpenMaxCalls <= 0 {
		config.HalfOpenMaxCalls = DefaultConfig.HalfOpenMaxCalls
	}
	if config.HalfOpenSuccesses <= 0 {
		config.HalfOpenSuccesses = DefaultConfig.HalfOpenSuccesses
	}
	if config.SuccessThreshold <= 0 {
		config.SuccessThreshold = DefaultConfig.SuccessThreshold
	}

	bucketCount := 10
	bucketSize := config.WindowSize / time.Duration(bucketCount)

	return &CircuitBreaker{
		state:       StateClosed,
		config:      config,
		window:      make([]windowBucket, bucketCount),
		bucketCount: bucketCount,
		bucketSize:  bucketSize,
		lastTime:    time.Now(),
		listeners:   make([]StateChangeListener, 0),
	}
}

func (cb *CircuitBreaker) WithName(name string) *CircuitBreaker {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	cb.name = name
	return cb
}

func (cb *CircuitBreaker) AddStateChangeListener(listener StateChangeListener) {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	cb.listeners = append(cb.listeners, listener)
}

func (cb *CircuitBreaker) Allow() bool {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	cb.advanceWindow()

	switch cb.state {
	case StateClosed:
		return true
	case StateOpen:
		if time.Since(cb.openTime) >= cb.config.Timeout {
			cb.setState(StateHalfOpen)
			cb.halfOpenCnt = 0
			cb.halfOpenSuccessCnt = 0
			cb.halfOpenFailureCnt = 0
			return true
		}
		return false
	case StateHalfOpen:
		if cb.halfOpenCnt < cb.config.HalfOpenMaxCalls {
			cb.halfOpenCnt++
			return true
		}
		return false
	default:
		return false
	}
}

func (cb *CircuitBreaker) Call(fn func() error, fallback func(error) error) error {
	if !cb.Allow() {
		if fallback != nil {
			return fallback(ErrCircuitOpen)
		}
		return ErrCircuitOpen
	}

	err := fn()
	cb.Record(err == nil)
	if err != nil && fallback != nil {
		return fallback(err)
	}
	return err
}

func (cb *CircuitBreaker) Record(success bool) {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	switch cb.state {
	case StateClosed:
		idx := cb.currentBucketIndex()
		if success {
			cb.window[idx].success++
		} else {
			cb.window[idx].failure++
		}
		if cb.shouldTrip() {
			cb.setState(StateOpen)
		}

	case StateOpen:
		idx := cb.currentBucketIndex()
		if success {
			cb.window[idx].success++
		} else {
			cb.window[idx].failure++
		}

	case StateHalfOpen:
		if success {
			cb.halfOpenSuccessCnt++
		} else {
			cb.halfOpenFailureCnt++
			cb.setState(StateOpen)
			return
		}

		if cb.halfOpenSuccessCnt >= cb.config.HalfOpenSuccesses {
			cb.resetWindow()
			cb.setState(StateClosed)
		} else if cb.halfOpenCnt >= cb.config.HalfOpenMaxCalls {
			if cb.halfOpenFailureCnt > 0 {
				cb.setState(StateOpen)
			} else {
				cb.resetWindow()
				cb.setState(StateClosed)
			}
		}
	}
}

func (cb *CircuitBreaker) State() State {
	cb.mu.RLock()
	defer cb.mu.RUnlock()
	cb.advanceWindowNoLock()
	return cb.state
}

func (cb *CircuitBreaker) Metrics() metrics {
	cb.mu.RLock()
	defer cb.mu.RUnlock()

	var totalSuccess, totalFailure int64
	for _, b := range cb.window {
		totalSuccess += b.success
		totalFailure += b.failure
	}

	total := totalSuccess + totalFailure
	var errorRate float64
	if total > 0 {
		errorRate = float64(totalFailure) / float64(total)
	}

	return metrics{
		TotalSuccess: totalSuccess,
		TotalFailure: totalFailure,
		ErrorRate:    errorRate,
	}
}

func (cb *CircuitBreaker) Reset() {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	cb.resetWindow()
	cb.setState(StateClosed)
}

func (cb *CircuitBreaker) ForceOpen() {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	cb.setState(StateOpen)
}

func (cb *CircuitBreaker) ForceClosed() {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	cb.resetWindow()
	cb.setState(StateClosed)
}

func (cb *CircuitBreaker) setState(s State) {
	if cb.state == s {
		return
	}
	oldState := cb.state
	cb.state = s
	if s == StateOpen {
		cb.openTime = time.Now()
	}

	for _, listener := range cb.listeners {
		listener(oldState, s)
	}
}

func (cb *CircuitBreaker) shouldTrip() bool {
	var totalSuccess, totalFailure int64
	for _, b := range cb.window {
		totalSuccess += b.success
		totalFailure += b.failure
	}

	total := totalSuccess + totalFailure
	if total < int64(cb.config.MinRequests) {
		return false
	}

	errorRate := float64(totalFailure) / float64(total)
	return errorRate >= cb.config.ErrorThreshold
}

func (cb *CircuitBreaker) advanceWindow() {
	now := time.Now()
	elapsed := now.Sub(cb.lastTime)
	bucketsPassed := int(elapsed / cb.bucketSize)

	if bucketsPassed <= 0 {
		return
	}

	if bucketsPassed >= cb.bucketCount {
		cb.resetWindow()
		cb.lastTime = now
		return
	}

	for i := 1; i <= bucketsPassed; i++ {
		idx := (cb.lastBucket + i) % cb.bucketCount
		cb.window[idx] = windowBucket{}
	}

	cb.lastBucket = (cb.lastBucket + bucketsPassed) % cb.bucketCount
	cb.lastTime = cb.lastTime.Add(time.Duration(bucketsPassed) * cb.bucketSize)
}

func (cb *CircuitBreaker) advanceWindowNoLock() {
	now := time.Now()
	elapsed := now.Sub(cb.lastTime)
	bucketsPassed := int(elapsed / cb.bucketSize)

	if bucketsPassed <= 0 {
		return
	}

	if bucketsPassed >= cb.bucketCount {
		for i := range cb.window {
			cb.window[i] = windowBucket{}
		}
		cb.lastBucket = 0
		cb.lastTime = now
		return
	}

	for i := 1; i <= bucketsPassed; i++ {
		idx := (cb.lastBucket + i) % cb.bucketCount
		cb.window[idx] = windowBucket{}
	}

	cb.lastBucket = (cb.lastBucket + bucketsPassed) % cb.bucketCount
	cb.lastTime = cb.lastTime.Add(time.Duration(bucketsPassed) * cb.bucketSize)
}

func (cb *CircuitBreaker) currentBucketIndex() int {
	elapsed := time.Since(cb.lastTime)
	bucketsPassed := int(elapsed / cb.bucketSize)
	return (cb.lastBucket + bucketsPassed) % cb.bucketCount
}

func (cb *CircuitBreaker) resetWindow() {
	for i := range cb.window {
		cb.window[i] = windowBucket{}
	}
	cb.lastBucket = 0
	cb.halfOpenCnt = 0
	cb.halfOpenSuccessCnt = 0
	cb.halfOpenFailureCnt = 0
}
