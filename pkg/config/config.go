package config

import (
	"time"

	"github.com/lightmesh/lightmesh/pkg/common/types"
)

type ProxyConfig struct {
	Name      string       `json:"name"`
	Namespace string       `json:"namespace"`
	Admin     AdminConfig  `json:"admin"`
	Listeners []Listener   `json:"listeners"`
	Clusters  []Cluster    `json:"clusters"`
	Routes    []types.TrafficRoute `json:"routes"`
}

type AdminConfig struct {
	Address string `json:"address"`
	Port    int    `json:"port"`
}

type Listener struct {
	Name     string        `json:"name"`
	Address  string        `json:"address"`
	Port     int           `json:"port"`
	Protocol types.Protocol `json:"protocol"`
	FilterChain []FilterChain `json:"filterChain"`
}

type FilterChain struct {
	Name    string   `json:"name"`
	Filters []Filter `json:"filters"`
}

type Filter struct {
	Name   string                 `json:"name"`
	Type   string                 `json:"type"`
	Config map[string]interface{} `json:"config,omitempty"`
}

type Cluster struct {
	Name           string                  `json:"name"`
	ServiceName    string                  `json:"serviceName"`
	Namespace      string                  `json:"namespace"`
	ConnectTimeout time.Duration           `json:"connectTimeout"`
	Endpoints      []types.Endpoint        `json:"endpoints,omitempty"`
	LbPolicy       string                  `json:"lbPolicy"`
	TrafficPolicy  *types.TrafficPolicy    `json:"trafficPolicy,omitempty"`
	HealthCheck    *HealthCheckConfig      `json:"healthCheck,omitempty"`
}

type HealthCheckConfig struct {
	Protocol           types.Protocol `json:"protocol"`
	Port               int            `json:"port"`
	Path               string         `json:"path,omitempty"`
	Interval           time.Duration  `json:"interval"`
	Timeout            time.Duration  `json:"timeout"`
	HealthyThreshold   int            `json:"healthyThreshold"`
	UnhealthyThreshold int            `json:"unhealthyThreshold"`
}

type ControlPlaneConfig struct {
	Server      ServerConfig      `json:"server"`
	XDS         XDSConfig         `json:"xds"`
	Metrics     MetricsConfig     `json:"metrics"`
	Registry    RegistryConfig    `json:"registry"`
	ConfigStore ConfigStoreConfig `json:"configStore"`
	Telemetry   TelemetryConfig   `json:"telemetry"`
	Security    SecurityConfig    `json:"security"`
}

type ServerConfig struct {
	Address      string        `json:"address"`
	GrpcPort     int           `json:"grpcPort"`
	HttpPort     int           `json:"httpPort"`
	ReadTimeout  time.Duration `json:"readTimeout"`
	WriteTimeout time.Duration `json:"writeTimeout"`
	IdleTimeout  time.Duration `json:"idleTimeout"`
}

type RegistryConfig struct {
	Type     string                 `json:"type"`
	Address  string                 `json:"address"`
	Timeout  time.Duration          `json:"timeout"`
	Username string                 `json:"username,omitempty"`
	Password string                 `json:"password,omitempty"`
	TLS      *TLSConfig             `json:"tls,omitempty"`
	Options  map[string]interface{} `json:"options,omitempty"`
}

type XDSConfig struct {
	Address string        `json:"address"`
	Port    int           `json:"port"`
	Timeout time.Duration `json:"timeout"`
}

type MetricsConfig struct {
	Address string `json:"address"`
	Port    int    `json:"port"`
}

type ConfigStoreConfig struct {
	Type     string        `json:"type"`
	Address  string        `json:"address"`
	Timeout  time.Duration `json:"timeout"`
	TLS      *TLSConfig    `json:"tls,omitempty"`
}

type TelemetryConfig struct {
	Metrics MetricsConfig `json:"metrics"`
	Tracing TracingConfig `json:"tracing"`
	Logging LoggingConfig `json:"logging"`
}

type MetricsConfig struct {
	Enabled bool   `json:"enabled"`
	Address string `json:"address"`
	Port    int    `json:"port"`
	Path    string `json:"path"`
}

type TracingConfig struct {
	Enabled  bool        `json:"enabled"`
	Type     string      `json:"type"`
	Endpoint string      `json:"endpoint"`
	Sampling float64     `json:"sampling"`
	TLS      *TLSConfig  `json:"tls,omitempty"`
}

type LoggingConfig struct {
	Level  string `json:"level"`
	Format string `json:"format"`
	Output string `json:"output"`
}

type SecurityConfig struct {
	MTLS    *MTLSConfig    `json:"mtls,omitempty"`
	JWT     *JWTConfig     `json:"jwt,omitempty"`
	RBAC    *RBACConfig    `json:"rbac,omitempty"`
}

type TLSConfig struct {
	Enabled            bool   `json:"enabled"`
	CertificateFile    string `json:"certificateFile"`
	PrivateKeyFile     string `json:"privateKeyFile"`
	CACertificateFile  string `json:"caCertificateFile"`
	InsecureSkipVerify bool   `json:"insecureSkipVerify,omitempty"`
}

type MTLSConfig struct {
	Enabled bool       `json:"enabled"`
	Mode    string     `json:"mode"`
	TLS     *TLSConfig `json:"tls"`
}

type JWTConfig struct {
	Enabled     bool     `json:"enabled"`
	Issuer      string   `json:"issuer"`
	Audience    string   `json:"audience"`
	JwksUri     string   `json:"jwksUri"`
	PublicKey   string   `json:"publicKey,omitempty"`
	TokenHeader string   `json:"tokenHeader,omitempty"`
}

type RBACConfig struct {
	Enabled bool   `json:"enabled"`
	Policies []Policy `json:"policies"`
}

type Policy struct {
	Name        string            `json:"name"`
	Permissions []Permission      `json:"permissions"`
	Principals  []string          `json:"principals"`
}

type Permission struct {
	Methods []string `json:"methods"`
	Paths   []string `json:"paths"`
}

func DefaultControlPlaneConfig() *ControlPlaneConfig {
	return &ControlPlaneConfig{
		Server: ServerConfig{
			Address:      "0.0.0.0",
			GrpcPort:     6565,
			HttpPort:     8080,
			ReadTimeout:  30 * time.Second,
			WriteTimeout: 30 * time.Second,
			IdleTimeout:  60 * time.Second,
		},
		XDS: XDSConfig{
			Address: "0.0.0.0",
			Port:    18000,
			Timeout: 30 * time.Second,
		},
		Metrics: MetricsConfig{
			Address: "0.0.0.0",
			Port:    19090,
		},
		Registry: RegistryConfig{
			Type:    "static",
			Address: "",
			Timeout: 10 * time.Second,
		},
		ConfigStore: ConfigStoreConfig{
			Type:    "etcd",
			Address: "localhost:2379",
			Timeout: 10 * time.Second,
		},
		Telemetry: TelemetryConfig{
			Metrics: MetricsConfig{
				Enabled: true,
				Address: "0.0.0.0",
				Port:    9090,
				Path:    "/metrics",
			},
			Tracing: TracingConfig{
				Enabled:  false,
				Type:     "jaeger",
				Endpoint: "http://localhost:14268/api/traces",
				Sampling: 1.0,
			},
			Logging: LoggingConfig{
				Level:  "info",
				Format: "json",
				Output: "stdout",
			},
		},
	}
}
