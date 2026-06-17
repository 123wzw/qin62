package router

import (
	"context"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestNewFaultInjector(t *testing.T) {
	t.Run("create with config", func(t *testing.T) {
		config := FaultConfig{
			DelayPercent:  0.1,
			DelayDuration: 100 * time.Millisecond,
			ErrorPercent:  0.05,
			ErrorMessage:  "injected error",
		}

		fi := NewFaultInjector(config)
		assert.NotNil(t, fi)
		assert.Equal(t, config, fi.GetConfig())
	})

	t.Run("create with empty config", func(t *testing.T) {
		fi := NewFaultInjector(FaultConfig{})
		assert.NotNil(t, fi)
	})
}

func TestFaultInjector_Inject_Delay(t *testing.T) {
	t.Run("delay injection", func(t *testing.T) {
		config := FaultConfig{
			DelayPercent:  1.0,
			DelayDuration: 50 * time.Millisecond,
		}

		fi := &FaultInjector{
			config: config,
			r:      rand.New(rand.NewSource(1)),
		}

		req := httptest.NewRequest("GET", "/api/test", nil)
		start := time.Now()

		err := fi.Inject(req)
		elapsed := time.Since(start)

		assert.NoError(t, err)
		assert.GreaterOrEqual(t, elapsed, 50*time.Millisecond)
	})

	t.Run("no delay when percent is zero", func(t *testing.T) {
		config := FaultConfig{
			DelayPercent:  0.0,
			DelayDuration: 100 * time.Millisecond,
		}

		fi := NewFaultInjector(config)
		req := httptest.NewRequest("GET", "/api/test", nil)
		start := time.Now()

		err := fi.Inject(req)
		elapsed := time.Since(start)

		assert.NoError(t, err)
		assert.Less(t, elapsed, 10*time.Millisecond)
	})

	t.Run("delay respects context cancellation", func(t *testing.T) {
		config := FaultConfig{
			DelayPercent:  1.0,
			DelayDuration: 100 * time.Millisecond,
		}

		fi := &FaultInjector{
			config: config,
			r:      rand.New(rand.NewSource(1)),
		}

		ctx, cancel := context.WithCancel(context.Background())
		req := httptest.NewRequest("GET", "/api/test", nil)
		req = req.WithContext(ctx)

		go func() {
			time.Sleep(10 * time.Millisecond)
			cancel()
		}()

		start := time.Now()
		err := fi.Inject(req)
		elapsed := time.Since(start)

		assert.Error(t, err)
		assert.Equal(t, context.Canceled, err)
		assert.Less(t, elapsed, 50*time.Millisecond)
	})
}

func TestFaultInjector_Inject_Error(t *testing.T) {
	t.Run("error injection", func(t *testing.T) {
		config := FaultConfig{
			ErrorPercent: 1.0,
			ErrorMessage: "test error message",
		}

		fi := &FaultInjector{
			config: config,
			r:      rand.New(rand.NewSource(1)),
		}

		req := httptest.NewRequest("GET", "/api/test", nil)
		err := fi.Inject(req)

		assert.Error(t, err)
		assert.Equal(t, "test error message", err.Error())
	})

	t.Run("default error message", func(t *testing.T) {
		config := FaultConfig{
			ErrorPercent: 1.0,
		}

		fi := &FaultInjector{
			config: config,
			r:      rand.New(rand.NewSource(1)),
		}

		req := httptest.NewRequest("GET", "/api/test", nil)
		err := fi.Inject(req)

		assert.Error(t, err)
		assert.Equal(t, "injected fault error", err.Error())
	})

	t.Run("no error when percent is zero", func(t *testing.T) {
		config := FaultConfig{
			ErrorPercent: 0.0,
		}

		fi := NewFaultInjector(config)
		req := httptest.NewRequest("GET", "/api/test", nil)

		for i := 0; i < 100; i++ {
			err := fi.Inject(req)
			assert.NoError(t, err)
		}
	})
}

func TestFaultInjector_Inject_Both(t *testing.T) {
	t.Run("delay then error", func(t *testing.T) {
		config := FaultConfig{
			DelayPercent:  1.0,
			DelayDuration: 20 * time.Millisecond,
			ErrorPercent:  1.0,
			ErrorMessage:  "delayed error",
		}

		fi := &FaultInjector{
			config: config,
			r:      rand.New(rand.NewSource(42)),
		}

		req := httptest.NewRequest("GET", "/api/test", nil)
		start := time.Now()

		err := fi.Inject(req)
		elapsed := time.Since(start)

		assert.Error(t, err)
		assert.Equal(t, "delayed error", err.Error())
		assert.GreaterOrEqual(t, elapsed, 20*time.Millisecond)
	})
}

func TestFaultInjector_UpdateConfig(t *testing.T) {
	t.Run("update config dynamically", func(t *testing.T) {
		fi := NewFaultInjector(FaultConfig{
			ErrorPercent: 0.0,
		})

		req := httptest.NewRequest("GET", "/api/test", nil)
		assert.NoError(t, fi.Inject(req))

		fi.UpdateConfig(FaultConfig{
			ErrorPercent: 1.0,
		})

		fi.r = rand.New(rand.NewSource(1))
		err := fi.Inject(req)
		assert.Error(t, err)
	})
}

func TestFaultInjector_GetConfig(t *testing.T) {
	t.Run("get config returns copy", func(t *testing.T) {
		config := FaultConfig{
			DelayPercent:  0.5,
			DelayDuration: 100 * time.Millisecond,
			ErrorPercent:  0.1,
		}

		fi := NewFaultInjector(config)
		got := fi.GetConfig()

		got.DelayPercent = 0.9
		got2 := fi.GetConfig()

		assert.Equal(t, 0.5, got2.DelayPercent)
	})
}

func TestFaultInjector_PercentageDistribution(t *testing.T) {
	t.Run("error percentage distribution", func(t *testing.T) {
		config := FaultConfig{
			ErrorPercent: 0.3,
		}

		fi := &FaultInjector{
			config: config,
			r:      rand.New(rand.NewSource(99)),
		}

		req := httptest.NewRequest("GET", "/api/test", nil)

		errorCount := 0
		total := 10000

		for i := 0; i < total; i++ {
			err := fi.Inject(req)
			if err != nil {
				errorCount++
			}
		}

		assert.InDelta(t, 3000, errorCount, 200)
	})

	t.Run("delay percentage distribution", func(t *testing.T) {
		config := FaultConfig{
			DelayPercent:  0.7,
			DelayDuration: time.Microsecond,
		}

		fi := &FaultInjector{
			config: config,
			r:      rand.New(rand.NewSource(123)),
		}

		req := httptest.NewRequest("GET", "/api/test", nil)

		var totalDuration time.Duration
		total := 1000

		for i := 0; i < total; i++ {
			start := time.Now()
			fi.Inject(req)
			totalDuration += time.Since(start)
		}

		avgDuration := totalDuration / time.Duration(total)
		assert.Greater(t, avgDuration, time.Duration(0))
	})
}

func TestFaultInjector_Concurrent(t *testing.T) {
	t.Run("concurrent inject calls", func(t *testing.T) {
		config := FaultConfig{
			DelayPercent:  0.1,
			DelayDuration: time.Millisecond,
			ErrorPercent:  0.1,
		}

		fi := NewFaultInjector(config)

		var wg sync.WaitGroup
		for i := 0; i < 100; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				req := httptest.NewRequest("GET", "/api/test", nil)
				for j := 0; j < 100; j++ {
					fi.Inject(req)
				}
			}()
		}

		wg.Wait()
	})

	t.Run("concurrent update and inject", func(t *testing.T) {
		fi := NewFaultInjector(FaultConfig{})

		var wg sync.WaitGroup
		stop := make(chan struct{})

		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				select {
				case <-stop:
					return
				default:
					fi.UpdateConfig(FaultConfig{
						DelayPercent:  float64(i%10) / 10,
						DelayDuration: time.Duration(i%10) * time.Millisecond,
					})
					time.Sleep(time.Millisecond)
				}
			}
		}()

		for i := 0; i < 1000; i++ {
			req := httptest.NewRequest("GET", "/api/test", nil)
			fi.Inject(req)
		}

		close(stop)
		wg.Wait()
	})
}

func TestFaultInjector_BoundaryCases(t *testing.T) {
	t.Run("100 percent error", func(t *testing.T) {
		config := FaultConfig{
			ErrorPercent: 1.0,
		}

		fi := &FaultInjector{
			config: config,
			r:      rand.New(rand.NewSource(1)),
		}

		req := httptest.NewRequest("GET", "/api/test", nil)
		for i := 0; i < 100; i++ {
			err := fi.Inject(req)
			assert.Error(t, err)
		}
	})

	t.Run("zero percent both", func(t *testing.T) {
		config := FaultConfig{
			DelayPercent: 0.0,
			ErrorPercent: 0.0,
		}

		fi := NewFaultInjector(config)
		req := httptest.NewRequest("GET", "/api/test", nil)

		for i := 0; i < 1000; i++ {
			err := fi.Inject(req)
			assert.NoError(t, err)
		}
	})

	t.Run("very short delay", func(t *testing.T) {
		config := FaultConfig{
			DelayPercent:  1.0,
			DelayDuration: time.Nanosecond,
		}

		fi := &FaultInjector{
			config: config,
			r:      rand.New(rand.NewSource(1)),
		}

		req := httptest.NewRequest("GET", "/api/test", nil)
		err := fi.Inject(req)
		assert.NoError(t, err)
	})
}
