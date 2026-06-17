package ratelimit

import (
	"sync"
	"time"
)

type SlidingWindowLimiter struct {
	mu          sync.Mutex
	limit       int
	windowSize  time.Duration
	bucketCount int
	bucketSize  time.Duration
	buckets     []int
	lastBucket  int
	lastTime    time.Time
	nowFn       nowFunc
}

func NewSlidingWindowLimiter(limit int, windowSize time.Duration) *SlidingWindowLimiter {
	bucketCount := 10
	return &SlidingWindowLimiter{
		limit:       limit,
		windowSize:  windowSize,
		bucketCount: bucketCount,
		bucketSize:  windowSize / time.Duration(bucketCount),
		buckets:     make([]int, bucketCount),
		lastBucket:  0,
		lastTime:    time.Now(),
		nowFn:       defaultNow,
	}
}

func (sw *SlidingWindowLimiter) Allow() bool {
	return sw.AllowN(1)
}

func (sw *SlidingWindowLimiter) AllowN(n int) bool {
	sw.mu.Lock()
	defer sw.mu.Unlock()

	sw.advanceWindow()

	total := sw.sumBuckets()
	if total+n <= sw.limit {
		idx := sw.currentBucketIndex()
		sw.buckets[idx] += n
		return true
	}
	return false
}

func (sw *SlidingWindowLimiter) Reset() {
	sw.mu.Lock()
	defer sw.mu.Unlock()
	for i := range sw.buckets {
		sw.buckets[i] = 0
	}
	sw.lastBucket = 0
	sw.lastTime = sw.nowFn()
}

func (sw *SlidingWindowLimiter) advanceWindow() {
	now := sw.nowFn()
	elapsed := now.Sub(sw.lastTime)
	bucketsPassed := int(elapsed / sw.bucketSize)

	if bucketsPassed <= 0 {
		return
	}

	if bucketsPassed >= sw.bucketCount {
		sw.resetBuckets()
		sw.lastTime = now
		return
	}

	for i := 1; i <= bucketsPassed; i++ {
		idx := (sw.lastBucket + i) % sw.bucketCount
		sw.buckets[idx] = 0
	}

	sw.lastBucket = (sw.lastBucket + bucketsPassed) % sw.bucketCount
	sw.lastTime = sw.lastTime.Add(time.Duration(bucketsPassed) * sw.bucketSize)
}

func (sw *SlidingWindowLimiter) currentBucketIndex() int {
	elapsed := sw.nowFn().Sub(sw.lastTime)
	bucketsPassed := int(elapsed / sw.bucketSize)
	return (sw.lastBucket + bucketsPassed) % sw.bucketCount
}

func (sw *SlidingWindowLimiter) sumBuckets() int {
	total := 0
	for _, v := range sw.buckets {
		total += v
	}
	return total
}

func (sw *SlidingWindowLimiter) resetBuckets() {
	for i := range sw.buckets {
		sw.buckets[i] = 0
	}
	sw.lastBucket = 0
}

func (sw *SlidingWindowLimiter) CurrentCount() int {
	sw.mu.Lock()
	defer sw.mu.Unlock()
	sw.advanceWindow()
	return sw.sumBuckets()
}
