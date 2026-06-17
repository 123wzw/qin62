package ratelimit

import (
	"sync"
	"time"
)

type TokenBucket struct {
	mu         sync.Mutex
	capacity   int64
	tokens     int64
	rate       float64
	lastUpdate time.Time
	nowFn      nowFunc
}

func NewTokenBucket(ratePerSecond float64, capacity int64) *TokenBucket {
	return &TokenBucket{
		capacity:   capacity,
		tokens:     capacity,
		rate:       ratePerSecond,
		lastUpdate: time.Now(),
		nowFn:      defaultNow,
	}
}

func (tb *TokenBucket) Allow() bool {
	return tb.AllowN(1)
}

func (tb *TokenBucket) AllowN(n int) bool {
	tb.mu.Lock()
	defer tb.mu.Unlock()

	tb.refill()

	if tb.tokens >= int64(n) {
		tb.tokens -= int64(n)
		return true
	}
	return false
}

func (tb *TokenBucket) Reset() {
	tb.mu.Lock()
	defer tb.mu.Unlock()
	tb.tokens = tb.capacity
	tb.lastUpdate = tb.nowFn()
}

func (tb *TokenBucket) refill() {
	now := tb.nowFn()
	elapsed := now.Sub(tb.lastUpdate).Seconds()
	newTokens := int64(elapsed * tb.rate)

	if newTokens > 0 {
		tb.tokens += newTokens
		if tb.tokens > tb.capacity {
			tb.tokens = tb.capacity
		}
		tb.lastUpdate = now
	}
}

func (tb *TokenBucket) Tokens() int64 {
	tb.mu.Lock()
	defer tb.mu.Unlock()
	tb.refill()
	return tb.tokens
}
