//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"math/rand"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	trafficcircuitbreaker "d:/标注项目/hbiaozhu/0601/qin62/pkg/traffic/circuitbreaker"
	"d:/标注项目/hbiaozhu/0601/qin62/test/testutils"
)

type FailingService struct {
	server           *testutils.TestServer
	port             int
	shouldFail       int32
	requestCount     int64
	successCount     int64
	failureCount     int64
	failureRate      float64
	delayDuration    time.Duration
	mu               sync.RWMutex
}

func NewFailingService(t *testing.T) *FailingService {
	fs := &FailingService{}

	mux := http.NewServeMux()
	mux.HandleFunc("/api", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&fs.requestCount, 1)

		if fs.delayDuration > 0 {
			time.Sleep(fs.delayDuration)
		}

		fs.mu.RLock()
		fr := fs.failureRate
		fs.mu.RUnlock()

		if fr > 0 && rand.Float64() < fr {
			atomic.AddInt64(&fs.failureCount, 1)
			w.WriteHeader(http.StatusInternalServerError)
			fmt.Fprint(w, `{"error": "internal server error"}`)
			return
		}

		atomic.AddInt64(&fs.successCount, 1)
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, `{"status": "ok"}`)
	})
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, "OK")
	})
	mux.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&fs.requestCount, 1)
		time.Sleep(2 * time.Second)
		atomic.AddInt64(&fs.successCount, 1)
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, `{"status": "slow ok"}`)
	})

	server, _, port := testutils.StartTestServer(mux)
	fs.server = server
	fs.port = port

	t.Cleanup(func() {
		server.Close()
	})

	return fs
}

func (s *FailingService) URL() string {
	return fmt.Sprintf("http://127.0.0.1:%d", s.port)
}

func (s *FailingService) SetFailureRate(rate float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failureRate = rate
}

func (s *FailingService) SetDelay(duration time.Duration) {
	s.delayDuration = duration
}

func (s *FailingService) RequestCount() int64 {
	return atomic.LoadInt64(&s.requestCount)
}

func (s *FailingService) SuccessCount() int64 {
	return atomic.LoadInt64(&s.successCount)
}

func (s *FailingService) FailureCount() int64 {
	return atomic.LoadInt64(&fs.failureCount)
}

func (s *FailingService) Reset() {
	atomic.StoreInt64(&s.requestCount, 0)
	atomic.StoreInt64(&s.successCount, 0)
	atomic.StoreInt64(&s.failureCount, 0)
	s.SetFailureRate(0)
	s.SetDelay(0)
}

var rand = NewRand()

type lockedRand struct {
	mu sync.Mutex
	r  *rand.Rand
}

func NewRand() *lockedRand {
	return &lockedRand{
		r: rand.New(rand.NewSource(time.Now().UnixNano())),
	}
}

func (lr *lockedRand) Float64() float64 {
	lr.mu.Lock()
	defer lr.mu.Unlock()
	return lr.r.Float64()
}

func TestE2E_CircuitBreaker_StateTransitions(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	service := NewFailingService(t)
	t.Logf("Service running at: %s", service.URL())

	err := testutils.WaitForHTTP(ctx, service.URL()+"/health", 10*time.Second)
	require.NoError(t, err)

	cb := trafficcircuitbreaker.NewCircuitBreaker("test-service", &trafficcircuitbreaker.Config{
		ErrorThreshold:     0.5,
		RequestVolumeThreshold: 20,
		SleepWindow:        5 * time.Second,
		HalfOpenRequests:   5,
		WindowSize:         10 * time.Second,
	})

	t.Run("closed to open on high error rate", func(t *testing.T) {
		service.Reset()
		cb.Reset()

		assert.Equal(t, trafficcircuitbreaker.StateClosed, cb.State())

		service.SetFailureRate(0.8)

		var successCount, failureCount int64
		breakerOpen := make(chan struct{})

		for i := 0; i < 100; i++ {
			select {
			case <-ctx.Done():
				return
			default:
				err := cb.Allow()
				if err != nil {
					t.Logf("Circuit breaker opened after %d requests", i)
					close(breakerOpen)
					break
				}

				resp, err := http.Get(service.URL() + "/api")
				if err == nil {
					if resp.StatusCode == http.StatusOK {
						cb.OnSuccess(time.Since(time.Now()))
						atomic.AddInt64(&successCount, 1)
					} else {
						cb.OnError(fmt.Errorf("status %d", resp.StatusCode))
						atomic.AddInt64(&failureCount, 1)
					}
					resp.Body.Close()
				} else {
					cb.OnError(err)
				}

				if cb.State() == trafficcircuitbreaker.StateOpen {
					t.Logf("Circuit breaker opened at request %d", i+1)
					break
				}

				time.Sleep(50 * time.Millisecond)
			}
		}

		assert.Eventually(t, func() bool {
			return cb.State() == trafficcircuitbreaker.StateOpen
		}, 30*time.Second, 100*time.Millisecond, "circuit breaker should open")

		t.Logf("Results: success=%d, failure=%d, service requests=%d",
			successCount, failureCount, service.RequestCount())
	})

	t.Run("open to half-open after sleep window", func(t *testing.T) {
		require.Equal(t, trafficcircuitbreaker.StateOpen, cb.State())

		t.Log("Waiting for sleep window...")
		time.Sleep(6 * time.Second)

		assert.Eventually(t, func() bool {
			return cb.State() == trafficcircuitbreaker.StateHalfOpen
		}, 10*time.Second, 500*time.Millisecond, "circuit breaker should transition to half-open")

		t.Logf("Circuit breaker is now in half-open state")
	})

	t.Run("half-open to closed on success", func(t *testing.T) {
		require.Equal(t, trafficcircuitbreaker.StateHalfOpen, cb.State())

		service.SetFailureRate(0)

		successCount := 0
		for i := 0; i < 10; i++ {
			select {
			case <-ctx.Done():
				return
			default:
				err := cb.Allow()
				if err != nil {
					t.Logf("Request rejected in half-open state: %v", err)
					continue
				}

				resp, err := http.Get(service.URL() + "/api")
				if err == nil {
					if resp.StatusCode == http.StatusOK {
						cb.OnSuccess(time.Since(time.Now()))
						successCount++
					} else {
						cb.OnError(fmt.Errorf("status %d", resp.StatusCode))
					}
					resp.Body.Close()
				}

				if cb.State() == trafficcircuitbreaker.StateClosed {
					t.Logf("Circuit breaker closed after %d successes", successCount)
					break
				}

				time.Sleep(100 * time.Millisecond)
			}
		}

		assert.Eventually(t, func() bool {
			return cb.State() == trafficcircuitbreaker.StateClosed
		}, 15*time.Second, 500*time.Millisecond, "circuit breaker should close")

		t.Logf("Half-open -> Closed after %d successful requests", successCount)
	})

	t.Run("half-open to open on failure", func(t *testing.T) {
		require.Equal(t, trafficcircuitbreaker.StateClosed, cb.State())

		service.SetFailureRate(1.0)

		for i := 0; i < 50; i++ {
			err := cb.Allow()
			if err != nil {
				break
			}

			resp, err := http.Get(service.URL() + "/api")
			if err == nil {
				if resp.StatusCode == http.StatusOK {
					cb.OnSuccess(time.Since(time.Now()))
				} else {
					cb.OnError(fmt.Errorf("status %d", resp.StatusCode))
				}
				resp.Body.Close()
			} else {
				cb.OnError(err)
			}

			if cb.State() == trafficcircuitbreaker.StateOpen {
				break
			}

			time.Sleep(50 * time.Millisecond)
		}

		assert.Equal(t, trafficcircuitbreaker.StateOpen, cb.State())

		service.SetFailureRate(0)
		time.Sleep(6 * time.Second)

		require.Equal(t, trafficcircuitbreaker.StateHalfOpen, cb.State())

		service.SetFailureRate(0.8)

		for i := 0; i < 10; i++ {
			err := cb.Allow()
			if err != nil {
				break
			}

			resp, err := http.Get(service.URL() + "/api")
			if err == nil {
				if resp.StatusCode == http.StatusOK {
					cb.OnSuccess(time.Since(time.Now()))
				} else {
					cb.OnError(fmt.Errorf("status %d", resp.StatusCode))
				}
				resp.Body.Close()
			} else {
				cb.OnError(err)
			}

			if cb.State() == trafficcircuitbreaker.StateOpen {
				break
			}

			time.Sleep(100 * time.Millisecond)
		}

		assert.Equal(t, trafficcircuitbreaker.StateOpen, cb.State(),
			"should go back to open from half-open on failures")
	})
}

func TestE2E_CircuitBreaker_FailureRecovery(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	service := NewFailingService(t)
	err := testutils.WaitForHTTP(ctx, service.URL()+"/health", 10*time.Second)
	require.NoError(t, err)

	cb := trafficcircuitbreaker.NewCircuitBreaker("recovery-test", &trafficcircuitbreaker.Config{
		ErrorThreshold:     0.6,
		RequestVolumeThreshold: 10,
		SleepWindow:        3 * time.Second,
		HalfOpenRequests:   3,
		WindowSize:         5 * time.Second,
	})

	service.SetFailureRate(0.8)

	t.Log("Phase 1: High failure rate, circuit should open")

	for i := 0; i < 50 && cb.State() != trafficcircuitbreaker.StateOpen; i++ {
		err := cb.Allow()
		if err != nil {
			break
		}

		resp, err := http.Get(service.URL() + "/api")
		if err == nil {
			if resp.StatusCode == http.StatusOK {
				cb.OnSuccess(time.Since(time.Now()))
			} else {
				cb.OnError(fmt.Errorf("status %d", resp.StatusCode))
			}
			resp.Body.Close()
		} else {
			cb.OnError(err)
		}
		time.Sleep(50 * time.Millisecond)
	}

	require.Equal(t, trafficcircuitbreaker.StateOpen, cb.State())
	failedOpenCount := service.RequestCount()
	t.Logf("Circuit opened after %d requests", failedOpenCount)

	initialRequests := service.RequestCount()

	rejectedCount := 0
	for i := 0; i < 20; i++ {
		err := cb.Allow()
		if err != nil {
			rejectedCount++
		}
		time.Sleep(100 * time.Millisecond)
	}

	assert.Greater(t, rejectedCount, 0, "should reject requests when open")
	assert.Equal(t, initialRequests, service.RequestCount(),
		"service should not receive requests when circuit is open")
	t.Logf("Rejected %d/%d requests while circuit open", rejectedCount, 20)

	t.Log("Phase 2: Service recovers, waiting for half-open")
	service.SetFailureRate(0)
	time.Sleep(4 * time.Second)

	assert.Equal(t, trafficcircuitbreaker.StateHalfOpen, cb.State())

	t.Log("Phase 3: Half-open state with healthy service")

	successfulRecovery := 0
	for i := 0; i < 20; i++ {
		err := cb.Allow()
		if err != nil {
			continue
		}

		resp, err := http.Get(service.URL() + "/api")
		if err == nil {
			if resp.StatusCode == http.StatusOK {
				cb.OnSuccess(time.Since(time.Now()))
				successfulRecovery++
			} else {
				cb.OnError(fmt.Errorf("status %d", resp.StatusCode))
			}
			resp.Body.Close()
		}

		if cb.State() == trafficcircuitbreaker.StateClosed {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}

	assert.Eventually(t, func() bool {
		return cb.State() == trafficcircuitbreaker.StateClosed
	}, 10*time.Second, 500*time.Millisecond)

	t.Logf("Recovered after %d successful half-open requests", successfulRecovery)

	t.Log("Phase 4: Normal operation after recovery")

	requestsAfterRecovery := 0
	for i := 0; i < 50; i++ {
		err := cb.Allow()
		require.NoError(t, err, "should allow all requests when closed")

		resp, err := http.Get(service.URL() + "/api")
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)
		cb.OnSuccess(time.Since(time.Now()))
		resp.Body.Close()
		requestsAfterRecovery++
	}

	t.Logf("Successfully processed %d requests after recovery", requestsAfterRecovery)
	assert.Equal(t, trafficcircuitbreaker.StateClosed, cb.State())
}

func TestE2E_CircuitBreaker_ConcurrentTraffic(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	service := NewFailingService(t)
	err := testutils.WaitForHTTP(ctx, service.URL()+"/health", 10*time.Second)
	require.NoError(t, err)

	cb := trafficcircuitbreaker.NewCircuitBreaker("concurrent-test", &trafficcircuitbreaker.Config{
		ErrorThreshold:     0.5,
		RequestVolumeThreshold: 30,
		SleepWindow:        4 * time.Second,
		HalfOpenRequests:   5,
		WindowSize:         8 * time.Second,
	})

	service.SetFailureRate(0.7)

	concurrency := 100
	requestsPerWorker := 30

	var (
		wg                    sync.WaitGroup
		allowedCount          int64
		rejectedCount         int64
		successfulCount       int64
		failedCount           int64
		stateChanges          int32
		lastState             trafficcircuitbreaker.State
	)

	lastState = trafficcircuitbreaker.StateClosed

	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < requestsPerWorker; j++ {
				select {
				case <-ctx.Done():
					return
				default:
					currentState := cb.State()
					if currentState != lastState {
						atomic.AddInt32(&stateChanges, 1)
						lastState = currentState
						t.Logf("State changed to: %v", currentState)
					}

					err := cb.Allow()
					if err != nil {
						atomic.AddInt64(&rejectedCount, 1)
						time.Sleep(50 * time.Millisecond)
						continue
					}

					atomic.AddInt64(&allowedCount, 1)

					resp, err := http.Get(service.URL() + "/api")
					if err == nil {
						if resp.StatusCode == http.StatusOK {
							cb.OnSuccess(time.Since(time.Now()))
							atomic.AddInt64(&successfulCount, 1)
						} else {
							cb.OnError(fmt.Errorf("status %d", resp.StatusCode))
							atomic.AddInt64(&failedCount, 1)
						}
						resp.Body.Close()
					} else {
						cb.OnError(err)
						atomic.AddInt64(&failedCount, 1)
					}

					time.Sleep(20 * time.Millisecond)
				}
			}
		}()
	}

	wg.Wait()

	t.Log("Concurrent traffic test results:")
	t.Logf("  Allowed: %d", atomic.LoadInt64(&allowedCount))
	t.Logf("  Rejected: %d", atomic.LoadInt64(&rejectedCount))
	t.Logf("  Successful: %d", atomic.LoadInt64(&successfulCount))
	t.Logf("  Failed: %d", atomic.LoadInt64(&failedCount))
	t.Logf("  State changes: %d", atomic.LoadInt32(&stateChanges))
	t.Logf("  Final state: %v", cb.State())
	t.Logf("  Service received: %d", service.RequestCount())

	assert.Greater(t, atomic.LoadInt64(&allowedCount), int64(0))
	assert.Greater(t, atomic.LoadInt64(&rejectedCount), int64(0))
	assert.Equal(t, trafficcircuitbreaker.StateOpen, cb.State())

	totalAttempts := atomic.LoadInt64(&allowedCount) + atomic.LoadInt64(&rejectedCount)
	assert.Equal(t, int64(concurrency*requestsPerWorker), totalAttempts)
}
