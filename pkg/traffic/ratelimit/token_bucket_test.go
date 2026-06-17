package ratelimit

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestNewTokenBucket(t *testing.T) {
	t.Run("create with valid params", func(t *testing.T) {
		tb := NewTokenBucket(10, 100)
		assert.NotNil(t, tb)
		assert.Equal(t, int64(100), tb.Tokens())
	})

	t.Run("create with zero capacity", func(t *testing.T) {
		tb := NewTokenBucket(10, 0)
		assert.NotNil(t, tb)
		assert.Equal(t, int64(0), tb.Tokens())
	})
}

func TestTokenBucket_Allow(t *testing.T) {
	t.Run("allow when tokens available", func(t *testing.T) {
		tb := NewTokenBucket(10, 5)

		for i := 0; i < 5; i++ {
			assert.True(t, tb.Allow())
		}
		assert.False(t, tb.Allow())
	})

	t.Run("refill tokens over time", func(t *testing.T) {
		tb := NewTokenBucket(100, 0)

		time.Sleep(20 * time.Millisecond)

		tokens := tb.Tokens()
		assert.GreaterOrEqual(t, tokens, int64(1))
		assert.LessOrEqual(t, tokens, int64(3))
	})

	t.Run("tokens capped at capacity", func(t *testing.T) {
		tb := NewTokenBucket(10, 5)

		time.Sleep(100 * time.Millisecond)

		assert.Equal(t, int64(5), tb.Tokens())
	})
}

func TestTokenBucket_AllowN(t *testing.T) {
	t.Run("allow n tokens when available", func(t *testing.T) {
		tb := NewTokenBucket(10, 10)

		assert.True(t, tb.AllowN(5))
		assert.Equal(t, int64(5), tb.Tokens())

		assert.True(t, tb.AllowN(5))
		assert.Equal(t, int64(0), tb.Tokens())

		assert.False(t, tb.AllowN(1))
	})

	t.Run("deny when insufficient tokens", func(t *testing.T) {
		tb := NewTokenBucket(10, 5)

		assert.False(t, tb.AllowN(10))
		assert.Equal(t, int64(5), tb.Tokens())
	})

	t.Run("allow zero tokens", func(t *testing.T) {
		tb := NewTokenBucket(10, 0)
		assert.True(t, tb.AllowN(0))
	})
}

func TestTokenBucket_Reset(t *testing.T) {
	t.Run("reset restores full capacity", func(t *testing.T) {
		tb := NewTokenBucket(10, 10)

		tb.AllowN(7)
		assert.Equal(t, int64(3), tb.Tokens())

		tb.Reset()
		assert.Equal(t, int64(10), tb.Tokens())
	})
}

func TestTokenBucket_Tokens(t *testing.T) {
	t.Run("tokens returns current count", func(t *testing.T) {
		tb := NewTokenBucket(10, 10)

		tb.Allow()
		assert.Equal(t, int64(9), tb.Tokens())

		tb.AllowN(3)
		assert.Equal(t, int64(6), tb.Tokens())
	})
}

func TestTokenBucket_Refill(t *testing.T) {
	t.Run("refill adds correct tokens", func(t *testing.T) {
		now := time.Now()
		tb := &TokenBucket{
			capacity:   100,
			tokens:     0,
			rate:       1000,
			lastUpdate: now.Add(-500 * time.Millisecond),
			nowFn: func() time.Time {
				return now
			},
		}

		tb.refill()
		assert.Equal(t, int64(500), tb.tokens)
	})

	t.Run("refill respects capacity", func(t *testing.T) {
		now := time.Now()
		tb := &TokenBucket{
			capacity:   100,
			tokens:     50,
			rate:       1000,
			lastUpdate: now.Add(-2 * time.Second),
			nowFn: func() time.Time {
				return now
			},
		}

		tb.refill()
		assert.Equal(t, int64(100), tb.tokens)
	})

	t.Run("no refill when no time elapsed", func(t *testing.T) {
		now := time.Now()
		tb := &TokenBucket{
			capacity:   100,
			tokens:     50,
			rate:       1000,
			lastUpdate: now,
			nowFn: func() time.Time {
				return now
			},
		}

		tb.refill()
		assert.Equal(t, int64(50), tb.tokens)
	})
}

func TestTokenBucket_Concurrent(t *testing.T) {
	t.Run("concurrent allow calls", func(t *testing.T) {
		tb := NewTokenBucket(1000, 1000)

		var wg sync.WaitGroup
		results := make(chan bool, 2000)

		for i := 0; i < 2000; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				results <- tb.Allow()
			}()
		}

		wg.Wait()
		close(results)

		allowed := 0
		denied := 0
		for r := range results {
			if r {
				allowed++
			} else {
				denied++
			}
		}

		assert.Equal(t, 1000, allowed)
		assert.Equal(t, 1000, denied)
	})

	t.Run("concurrent allow and reset", func(t *testing.T) {
		tb := NewTokenBucket(100, 100)

		var wg sync.WaitGroup
		stop := make(chan struct{})

		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				select {
				case <-stop:
					return
				default:
					tb.Reset()
					time.Sleep(time.Millisecond)
				}
			}
		}()

		for i := 0; i < 1000; i++ {
			tb.Allow()
		}

		close(stop)
		wg.Wait()
	})

	t.Run("concurrent allowN with different sizes", func(t *testing.T) {
		tb := NewTokenBucket(100, 1000)

		var wg sync.WaitGroup
		for i := 0; i < 100; i++ {
			wg.Add(1)
			go func(n int) {
				defer wg.Done()
				tb.AllowN(n % 5)
			}(i)
		}

		wg.Wait()
		assert.GreaterOrEqual(t, tb.Tokens(), int64(0))
	})
}

func TestTokenBucket_BoundaryCases(t *testing.T) {
	t.Run("zero rate", func(t *testing.T) {
		tb := NewTokenBucket(0, 5)

		for i := 0; i < 5; i++ {
			assert.True(t, tb.Allow())
		}
		assert.False(t, tb.Allow())

		time.Sleep(10 * time.Millisecond)
		assert.False(t, tb.Allow())
	})

	t.Run("very high rate", func(t *testing.T) {
		tb := NewTokenBucket(1000000, 100)

		time.Sleep(time.Millisecond)
		assert.Greater(t, tb.Tokens(), int64(100))
	})

	t.Run("single token bucket", func(t *testing.T) {
		tb := NewTokenBucket(1, 1)

		assert.True(t, tb.Allow())
		assert.False(t, tb.Allow())

		time.Sleep(2 * time.Second)
		assert.True(t, tb.Allow())
	})
}
