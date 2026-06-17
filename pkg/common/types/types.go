package types

import (
	"time"
)

type Protocol string

const (
	ProtocolHTTP    Protocol = "HTTP"
	ProtocolHTTPS   Protocol = "HTTPS"
	ProtocolGRPC    Protocol = "GRPC"
	ProtocolTCP     Protocol = "TCP"
	ProtocolUDP     Protocol = "UDP"
)

type HealthStatus string

const (
	HealthStatusHealthy   HealthStatus = "HEALTHY"
	HealthStatusUnhealthy HealthStatus = "UNHEALTHY"
	HealthStatusDegraded  HealthStatus = "DEGRADED"
	HealthStatusUnknown   HealthStatus = "UNKNOWN"
)

type Port struct {
	Name     string `json:"name"`
	Port     int    `json:"port"`
	Protocol Protocol `json:"protocol"`
}

type Service struct {
	Name        string            `json:"name"`
	Namespace   string            `json:"namespace"`
	Ports       []Port            `json:"ports"`
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations,omitempty"`
	CreatedAt   time.Time         `json:"createdAt"`
	UpdatedAt   time.Time         `json:"updatedAt"`
}

type Endpoint struct {
	Address      string            `json:"address"`
	Port         int               `json:"port"`
	HealthStatus HealthStatus      `json:"healthStatus"`
	Weight       int               `json:"weight"`
	Labels       map[string]string `json:"labels"`
	ServiceName  string            `json:"serviceName"`
	Namespace    string            `json:"namespace"`
	LastCheck    time.Time         `json:"lastCheck,omitempty"`
}

type ServiceInstance struct {
	Service  Service   `json:"service"`
	Endpoint Endpoint  `json:"endpoint"`
	LastSeen time.Time `json:"lastSeen"`
}

type Metadata struct {
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations,omitempty"`
}

type TrafficPolicy struct {
	LoadBalancer    *LoadBalancer    `json:"loadBalancer,omitempty"`
	CircuitBreaker  *CircuitBreaker  `json:"circuitBreaker,omitempty"`
	RateLimit       *RateLimit       `json:"rateLimit,omitempty"`
	FaultInjection  *FaultInjection  `json:"faultInjection,omitempty"`
	ConnectionPool  *ConnectionPool  `json:"connectionPool,omitempty"`
	OutlierDetection *OutlierDetection `json:"outlierDetection,omitempty"`
}

type LoadBalancer struct {
	Type string `json:"type"`
}

type ConnectionPool struct {
	MaxConnections int `json:"maxConnections"`
	ConnectTimeout time.Duration `json:"connectTimeout"`
}

type OutlierDetection struct {
	ConsecutiveErrors int `json:"consecutiveErrors"`
	Interval          time.Duration `json:"interval"`
	BaseEjectionTime  time.Duration `json:"baseEjectionTime"`
}
