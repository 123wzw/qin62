package circuitbreaker

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestNewCircuitBreaker(t *testing.T) {
	t.Run("default config", func(t *testing.T) {
		cb := NewCircuitBreaker(Config{})
		assert.NotNil(t, cb)
		assert.Equal(t, StateClosed, cb.State())
	})

	t.Run("custom config", func(t *testing.T) {
		cfg := Config{
			ErrorThreshold:    0.3,
			MinRequests:       10,
			WindowSize:        5 * time.Second,
			Timeout:           15 * time.Second,
			HalfOpenMaxCalls:  5,
			HalfOpenSuccesses: 3,
		}

		cb := NewCircuitBreaker(cfg)
		assert.NotNil(t, cb)
		assert.Equal(t, StateClosed, cb.State())
	})

	t.Run("invalid config values use defaults", func(t *testing.T) {
		cfg := Config{
			ErrorThreshold: -1,
			MinRequests:    -5,
			WindowSize:     -1 * time.Second,
			Timeout:        -1 * time.Second,
		}

		cb := NewCircuitBreaker(cfg)
		assert.NotNil(t, cb)
		assert.Equal(t, DefaultConfig.ErrorThreshold, cb.config.ErrorThreshold)
	})
}

// =====================================================================
// 用户问题1场景测试：分散错误（非连续）能否触发熔断
// =====================================================================

func TestCircuitBreaker_ScatteredErrors_UserGrayReleaseScenario(t *testing.T) {
	t.Run("灰度发布场景：分散的500错误触发熔断（20%错误率，1分钟窗口）", func(t *testing.T) {
		cb := NewCircuitBreaker(Config{
			ErrorThreshold:    0.2,
			MinRequests:       20,
			WindowSize:        60 * time.Second,
			Timeout:           30 * time.Second,
			HalfOpenMaxCalls:  10,
			HalfOpenSuccesses: 5,
		})

		totalRequests := 100
		errorRate := 0.25
		errorCount := int(float64(totalRequests) * errorRate)

		for i := 0; i < totalRequests; i++ {
			if !cb.Allow() {
				t.Fatalf("unexpected reject at request %d, state=%s", i, cb.State())
			}

			if i < errorCount {
				cb.Record(false)
			} else {
				cb.Record(true)
			}
		}

		assert.Equal(t, StateOpen, cb.State(),
			"25%%错误率（超过20%%阈值）应该触发熔断，实际状态：%s", cb.State())
		assert.False(t, cb.Allow(), "熔断后应拒绝所有请求")

		m := cb.Metrics()
		t.Logf("Metrics: total=%d, errors=%d, errorRate=%.2f%%",
			m.TotalSuccess+m.TotalFailure, m.TotalFailure, m.ErrorRate*100)
	})

	t.Run("错误分散不连续也能触发熔断（模拟灰度发布500错误）", func(t *testing.T) {
		cb := NewCircuitBreaker(Config{
			ErrorThreshold: 0.2,
			MinRequests:    20,
			WindowSize:     60 * time.Second,
			Timeout:        30 * time.Second,
		})

		for i := 0; i < 40; i++ {
			assert.True(t, cb.Allow(), "closed state should allow all")
			if i%4 == 0 {
				cb.Record(false)
			} else {
				cb.Record(true)
			}
		}

		m := cb.Metrics()
		t.Logf("40 requests: 10 errors (25%%), threshold=20%%")
		t.Logf("实际统计: success=%d, failure=%d, errorRate=%.2f",
			m.TotalSuccess, m.TotalFailure, m.ErrorRate)

		assert.Equal(t, StateOpen, cb.State(),
			"每4个请求错1个（25%）超过20%阈值，应该触发熔断")
	})

	t.Run("错误率低于阈值不触发熔断", func(t *testing.T) {
		cb := NewCircuitBreaker(Config{
			ErrorThreshold: 0.2,
			MinRequests:    20,
			WindowSize:     60 * time.Second,
		})

		for i := 0; i < 50; i++ {
			if !cb.Allow() {
				t.Fatalf("should not trip, stopped at %d", i)
			}
			if i%10 == 0 {
				cb.Record(false)
			} else {
				cb.Record(true)
			}
		}

		assert.Equal(t, StateClosed, cb.State(),
			"10%错误率低于20%阈值，不应触发熔断")
	})

	t.Run("未达到最小请求数不触发熔断", func(t *testing.T) {
		cb := NewCircuitBreaker(Config{
			ErrorThreshold: 0.2,
			MinRequests:    20,
			WindowSize:     60 * time.Second,
		})

		for i := 0; i < 5; i++ {
			cb.Allow()
			cb.Record(false)
		}

		assert.Equal(t, StateClosed, cb.State(),
			"只有5个请求，未达到MinRequests=20，不应熔断")
	})
}

// =====================================================================
// 用户问题1场景测试：半开状态探测恢复
// =====================================================================

func TestCircuitBreaker_HalfOpenState_UserRecoveryScenario(t *testing.T) {
	t.Run("半开状态：达到成功阈值恢复到关闭", func(t *testing.T) {
		cb := NewCircuitBreaker(Config{
			ErrorThreshold:    0.2,
			MinRequests:       20,
			Timeout:           10 * time.Millisecond,
			HalfOpenMaxCalls:  10,
			HalfOpenSuccesses: 5,
		})

		for i := 0; i < 30; i++ {
			cb.Allow()
			if i%4 == 0 {
				cb.Record(false)
			} else {
				cb.Record(true)
			}
		}
		assert.Equal(t, StateOpen, cb.State(), "先触发熔断")

		time.Sleep(20 * time.Millisecond)

		successCount := 0
		for i := 0; i < 10; i++ {
			if cb.Allow() {
				cb.Record(true)
				successCount++
				if successCount >= 5 {
					break
				}
			}
		}

		assert.Equal(t, StateClosed, cb.State(),
			"半开状态5个成功请求，应恢复到Closed。实际success=%d", successCount)
	})

	t.Run("半开状态：任一失败立即重新打开", func(t *testing.T) {
		cb := NewCircuitBreaker(Config{
			ErrorThreshold:    0.2,
			MinRequests:       20,
			Timeout:           10 * time.Millisecond,
			HalfOpenMaxCalls:  10,
			HalfOpenSuccesses: 5,
		})

		for i := 0; i < 30; i++ {
			cb.Allow()
			cb.Record(i%4 == 0)
		}
		assert.Equal(t, StateOpen, cb.State())

		time.Sleep(20 * time.Millisecond)

		cb.Allow()
		cb.Record(true)
		cb.Allow()
		cb.Record(false)

		assert.Equal(t, StateOpen, cb.State(),
			"半开状态有失败请求，应立即重新打开熔断")
	})

	t.Run("半开状态：请求数限制（HalfOpenMaxCalls）", func(t *testing.T) {
		cb := NewCircuitBreaker(Config{
			ErrorThreshold:    0.2,
			MinRequests:       20,
			Timeout:           10 * time.Millisecond,
			HalfOpenMaxCalls:  3,
			HalfOpenSuccesses: 5,
		})

		for i := 0; i < 30; i++ {
			cb.Allow()
			cb.Record(i%4 == 0)
		}
		assert.Equal(t, StateOpen, cb.State())

		time.Sleep(20 * time.Millisecond)

		allowed := 0
		for i := 0; i < 10; i++ {
			if cb.Allow() {
				allowed++
			}
		}

		assert.Equal(t, 3, allowed, "半开状态最多允许HalfOpenMaxCalls=3个请求通过")
		assert.Equal(t, StateHalfOpen, cb.State(),
			"3个请求通过但都没Record，仍保持半开")
	})

	t.Run("熔断后超时自动进入半开（探测恢复）", func(t *testing.T) {
		cb := NewCircuitBreaker(Config{
			ErrorThreshold:   0.2,
			MinRequests:      20,
			Timeout:          20 * time.Millisecond,
			HalfOpenMaxCalls: 3,
		})

		for i := 0; i < 30; i++ {
			cb.Allow()
			cb.Record(i%4 == 0)
		}
		assert.Equal(t, StateOpen, cb.State(), "初始应该熔断")
		assert.False(t, cb.Allow(), "熔断后应该拒绝")

		time.Sleep(30 * time.Millisecond)

		assert.True(t, cb.Allow(), "超时后进入半开，应允许探测请求")
		assert.Equal(t, StateHalfOpen, cb.State(), "状态应为半开")
	})
}

// =====================================================================
// 状态变更回调 + 监控指标
// =====================================================================

func TestCircuitBreaker_StateChangeListener(t *testing.T) {
	t.Run("状态变更时触发回调（用于监控告警）", func(t *testing.T) {
		var changes []struct {
			from State
			to   State
		}
		var mu sync.Mutex

		cb := NewCircuitBreaker(Config{
			ErrorThreshold:    0.2,
			MinRequests:       20,
			Timeout:           10 * time.Millisecond,
			HalfOpenMaxCalls:  5,
			HalfOpenSuccesses: 3,
		})

		cb.AddStateChangeListener(func(old, new State) {
			mu.Lock()
			changes = append(changes, struct {
				from State
				to   State
			}{old, new})
			mu.Unlock()
			t.Logf("State change: %s -> %s", old, new)
		})

		for i := 0; i < 30; i++ {
			cb.Allow()
			cb.Record(i%4 == 0)
		}

		mu.Lock()
		assert.Len(t, changes, 1, "应该有一次 Closed->Open 变更")
		assert.Equal(t, StateClosed, changes[0].from)
		assert.Equal(t, StateOpen, changes[0].to)
		mu.Unlock()

		time.Sleep(20 * time.Millisecond)
		cb.Allow()
		cb.Allow()
		cb.Allow()

		mu.Lock()
		assert.GreaterOrEqual(t, len(changes), 2, "应该有 Open->HalfOpen 变更")
		mu.Unlock()
	})
}

func TestCircuitBreaker_Metrics(t *testing.T) {
	t.Run("查询熔断器统计指标", func(t *testing.T) {
		cb := NewCircuitBreaker(Config{
			ErrorThreshold: 0.2,
			MinRequests:    10,
		})

		for i := 0; i < 100; i++ {
			cb.Allow()
			if i%5 == 0 {
				cb.Record(false)
			} else {
				cb.Record(true)
			}
		}

		m := cb.Metrics()
		assert.Equal(t, int64(80), m.TotalSuccess)
		assert.Equal(t, int64(20), m.TotalFailure)
		assert.InDelta(t, 0.2, m.ErrorRate, 0.01)
	})
}

func TestCircuitBreaker_ForceControl(t *testing.T) {
	t.Run("手动强制打开/关闭熔断器", func(t *testing.T) {
		cb := NewCircuitBreaker(Config{})
		assert.Equal(t, StateClosed, cb.State())

		cb.ForceOpen()
		assert.Equal(t, StateOpen, cb.State())
		assert.False(t, cb.Allow())

		cb.ForceClosed()
		assert.Equal(t, StateClosed, cb.State())
		assert.True(t, cb.Allow())
	})
}

func TestCircuitBreaker_CallWrapper(t *testing.T) {
	t.Run("Call方法封装Allow+Record+fallback", func(t *testing.T) {
		cb := NewCircuitBreaker(Config{
			ErrorThreshold: 0.5,
			MinRequests:    5,
		})

		var callCount int
		fn := func() error {
			callCount++
			if callCount <= 3 {
				return assert.AnError
			}
			return nil
		}

		for i := 0; i < 10; i++ {
			_ = cb.Call(fn, func(err error) error {
				return nil
			})
		}

		assert.Equal(t, StateOpen, cb.State(), "60%错误率应触发熔断")
	})
}

func TestCircuitBreaker_WindowSliding(t *testing.T) {
	t.Run("窗口滑动后旧错误过期（用户关心的另一个场景）", func(t *testing.T) {
		cb := NewCircuitBreaker(Config{
			ErrorThreshold: 0.3,
			MinRequests:    10,
			WindowSize:     50 * time.Millisecond,
		})

		for i := 0; i < 20; i++ {
			cb.Allow()
			if i < 10 {
				cb.Record(false)
			} else {
				cb.Record(true)
			}
		}
		assert.Equal(t, StateOpen, cb.State(), "50%错误率触发熔断")

		time.Sleep(100 * time.Millisecond)

		m := cb.Metrics()
		t.Logf("After window expired: total=%d, errors=%d",
			m.TotalSuccess+m.TotalFailure, m.TotalFailure)

		assert.Equal(t, StateClosed, cb.State(),
			"窗口过期后错误统计应清零，恢复关闭状态")
	})
}

func TestCircuitBreaker_Concurrent(t *testing.T) {
	t.Run("并发场景：灰度发布高并发下的熔断正确性", func(t *testing.T) {
		cb := NewCircuitBreaker(Config{
			ErrorThreshold:    0.2,
			MinRequests:       100,
			WindowSize:        60 * time.Second,
			Timeout:           50 * time.Millisecond,
			HalfOpenMaxCalls:  20,
			HalfOpenSuccesses: 10,
		})

		var tripped int32
		cb.AddStateChangeListener(func(old, new State) {
			if new == StateOpen {
				atomic.StoreInt32(&tripped, 1)
			}
		})

		var wg sync.WaitGroup
		goroutines := 50
		requestsPerGoroutine := 20
		errorRate := 0.25

		for g := 0; g < goroutines; g++ {
			wg.Add(1)
			go func(id int) {
				defer wg.Done()
				for r := 0; r < requestsPerGoroutine; r++ {
					if cb.Allow() {
						shouldFail := float64(r) < float64(requestsPerGoroutine)*errorRate
						cb.Record(!shouldFail)
					}
				}
			}(g)
		}
		wg.Wait()

		m := cb.Metrics()
		total := m.TotalSuccess + m.TotalFailure
		t.Logf("Concurrent test: goroutines=%d, total=%d, errors=%d, rate=%.2f%%",
			goroutines, total, m.TotalFailure, m.ErrorRate*100)

		assert.Equal(t, int32(1), atomic.LoadInt32(&tripped),
			"并发下25%错误率应触发熔断")
		assert.Equal(t, StateOpen, cb.State())
	})
}
