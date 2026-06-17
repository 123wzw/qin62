package ratelimit

import "time"

type RateLimiter interface {
	Allow() bool
	AllowN(n int) bool
	Reset()
}

type rlError struct {
	msg string
}

func (e *rlError) Error() string {
	return e.msg
}

var ErrRateLimitExceeded = &rlError{"rate limit exceeded"}

type nowFunc func() time.Time

func defaultNow() time.Time {
	return time.Now()
}
