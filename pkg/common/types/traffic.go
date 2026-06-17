package types

import (
	"time"
)

type RouteMatch struct {
	Headers []HeaderMatch `json:"headers,omitempty"`
	Uri     *StringMatch `json:"uri,omitempty"`
	Method  *StringMatch `json:"method,omitempty"`
}

type StringMatch struct {
	Exact  string `json:"exact,omitempty"`
	Prefix string `json:"prefix,omitempty"`
	Regex  string `json:"regex,omitempty"`
}

type HeaderMatch struct {
	Name  string      `json:"name"`
	Value StringMatch `json:"value"`
}

type WeightedRoute struct {
	ServiceName string `json:"serviceName"`
	Namespace   string `json:"namespace"`
	Weight      int    `json:"weight"`
}

type Route struct {
	Name          string            `json:"name"`
	Match         *RouteMatch     `json:"match"`
	Routes        []WeightedRoute `json:"routes"`
	Timeout       time.Duration   `json:"timeout,omitempty"`
	RetryPolicy   *RetryPolicy    `json:"retryPolicy,omitempty"`
	FaultInjection *FaultInjection `json:"faultInjection,omitempty"`
}

type RetryPolicy struct {
	MaxRetries      int           `json:"maxRetries"`
	RetryOn           string        `json:"retryOn"`
	PerTryTimeout    time.Duration `json:"perTryTimeout,omitempty"`
}

type DelayInjection struct {
	Percentage float64       `json:"percentage"`
	Delay      time.Duration `json:"delay"`
}

type ErrorInjection struct {
	Percentage float64 `json:"percentage"`
	StatusCode int     `json:"statusCode"`
}

type FaultInjection struct {
	Delay *DelayInjection `json:"delay,omitempty"`
	Abort *ErrorInjection `json:"abort,omitempty"`
}

type CircuitBreakerState string

const (
	CircuitBreakerStateClosed   CircuitBreakerState = "CLOSED"
	CircuitBreakerStateOpen     CircuitBreakerState = "OPEN"
	CircuitBreakerStateHalfOpen CircuitBreakerState = "HALF_OPEN"
)

type CircuitBreaker struct {
	ErrorRateThreshold   float64       `json:"errorRateThreshold"`
	HalfOpenMaxCalls int           `json:"halfOpenMaxCalls"`
	MaxConcurrent    int           `json:"maxConcurrent"`
	SleepWindow    time.Duration `json:"sleepWindow"`
	MinRequestAmount int         `json:"minRequestAmount"`
	StatInterval    time.Duration `json:"statInterval"`
}

type RateLimitAlgorithm string

const (
	RateLimitAlgorithmTokenBucket RateLimitAlgorithm = "TOKEN_BUCKET"
	RateLimitAlgorithmLeakyBucket RateLimitAlgorithm = "LEAKY_BUCKET"
	RateLimitAlgorithmFixedWindow RateLimitAlgorithm = "FIXED_WINDOW"
	RateLimitAlgorithmSlidingWindow RateLimitAlgorithm = "SLIDING_WINDOW"
)

type TokenBucketConfig struct {
	MaxTokens     int           `json:"maxTokens"`
	RefillRate    int           `json:"refillRate"`
	RefillInterval time.Duration `json:"refillInterval"`
}

type RateLimit struct {
	Algorithm    RateLimitAlgorithm `json:"algorithm"`
	QPS          int              `json:"qps,omitempty"`
	Burst        int              `json:"burst,omitempty"`
	TokenBucket  *TokenBucketConfig `json:"tokenBucket,omitempty"`
}

type VirtualHost struct {
	Name    string  `json:"name"`
	Domains []string `json:"domains"`
	Routes  []Route  `json:"routes"`
}

type TrafficRoute struct {
	Name          string            `json:"name"`
	Namespace     string            `json:"namespace"`
	VirtualHosts  []VirtualHost     `json:"virtualHosts"`
}
