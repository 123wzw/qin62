package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/lightmesh/lightmesh/pkg/common/logging"
	"github.com/spf13/viper"
)

type ConfigType string

const (
	ConfigTypeControlPlane ConfigType = "controlplane"
	ConfigTypeProxy        ConfigType = "proxy"
)

type Loader struct {
	viper      *viper.Viper
	configType ConfigType
	configPath string
}

func NewLoader(configType ConfigType, configPath string) *Loader {
	v := viper.New()
	v.SetConfigType("yaml")
	v.SetEnvPrefix("LIGHTMESH")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()

	setDefaults(v, configType)

	return &Loader{
		viper:      v,
		configType: configType,
		configPath: configPath,
	}
}

func setDefaults(v *viper.Viper, configType ConfigType) {
	switch configType {
	case ConfigTypeControlPlane:
		v.SetDefault("server.address", "0.0.0.0")
		v.SetDefault("server.grpcPort", 6565)
		v.SetDefault("server.httpPort", 8080)
		v.SetDefault("server.readTimeout", "30s")
		v.SetDefault("server.writeTimeout", "30s")
		v.SetDefault("server.idleTimeout", "60s")

		v.SetDefault("registry.type", "etcd")
		v.SetDefault("registry.address", "localhost:2379")
		v.SetDefault("registry.timeout", "10s")

		v.SetDefault("configStore.type", "etcd")
		v.SetDefault("configStore.address", "localhost:2379")
		v.SetDefault("configStore.timeout", "10s")

		v.SetDefault("telemetry.metrics.enabled", true)
		v.SetDefault("telemetry.metrics.address", "0.0.0.0")
		v.SetDefault("telemetry.metrics.port", 9090)
		v.SetDefault("telemetry.metrics.path", "/metrics")

		v.SetDefault("telemetry.tracing.enabled", false)
		v.SetDefault("telemetry.tracing.type", "jaeger")
		v.SetDefault("telemetry.tracing.endpoint", "http://localhost:14268/api/traces")
		v.SetDefault("telemetry.tracing.sampling", 1.0)

		v.SetDefault("telemetry.logging.level", "info")
		v.SetDefault("telemetry.logging.format", "json")
		v.SetDefault("telemetry.logging.output", "stdout")

	case ConfigTypeProxy:
		v.SetDefault("admin.address", "127.0.0.1")
		v.SetDefault("admin.port", 9901)
	}
}

func (l *Loader) LoadControlPlaneConfig() (*ControlPlaneConfig, error) {
	if err := l.loadConfigFile(); err != nil {
		return nil, err
	}

	var config ControlPlaneConfig
	if err := l.viper.Unmarshal(&config); err != nil {
		return nil, fmt.Errorf("failed to unmarshal control plane config: %w", err)
	}

	if err := config.Validate(); err != nil {
		return nil, fmt.Errorf("invalid control plane config: %w", err)
	}

	return &config, nil
}

func (l *Loader) LoadProxyConfig() (*ProxyConfig, error) {
	if err := l.loadConfigFile(); err != nil {
		return nil, err
	}

	var config ProxyConfig
	if err := l.viper.Unmarshal(&config); err != nil {
		return nil, fmt.Errorf("failed to unmarshal proxy config: %w", err)
	}

	if err := config.Validate(); err != nil {
		return nil, fmt.Errorf("invalid proxy config: %w", err)
	}

	return &config, nil
}

func (l *Loader) loadConfigFile() error {
	if l.configPath == "" {
		configFile := fmt.Sprintf("%s.yaml", l.configType)
		searchPaths := []string{
			".",
			"./config",
			"/etc/lightmesh",
			"$HOME/.lightmesh",
		}

		for _, path := range searchPaths {
			fullPath := filepath.Join(path, configFile)
			if _, err := os.Stat(fullPath); err == nil {
				l.configPath = fullPath
				break
			}
		}
	}

	if l.configPath == "" {
		logging.Warn("No config file found, using defaults")
		return nil
	}

	logging.WithField("configPath", l.configPath).Info("Loading config file")
	l.viper.SetConfigFile(l.configPath)

	if err := l.viper.ReadInConfig(); err != nil {
		return fmt.Errorf("failed to read config file %s: %w", l.configPath, err)
	}

	return nil
}

func (l *Loader) GetString(key string) string {
	return l.viper.GetString(key)
}

func (l *Loader) GetInt(key string) int {
	return l.viper.GetInt(key)
}

func (l *Loader) GetBool(key string) bool {
	return l.viper.GetBool(key)
}

func (l *Loader) Set(key string, value interface{}) {
	l.viper.Set(key, value)
}

func (c *ControlPlaneConfig) Validate() error {
	if c.Server.GrpcPort <= 0 || c.Server.GrpcPort > 65535 {
		return fmt.Errorf("invalid grpc port: %d", c.Server.GrpcPort)
	}
	if c.Server.HttpPort <= 0 || c.Server.HttpPort > 65535 {
		return fmt.Errorf("invalid http port: %d", c.Server.HttpPort)
	}
	if c.Registry.Address == "" {
		return fmt.Errorf("registry address is required")
	}
	if c.ConfigStore.Address == "" {
		return fmt.Errorf("config store address is required")
	}
	return nil
}

func (c *ProxyConfig) Validate() error {
	if c.Name == "" {
		return fmt.Errorf("proxy name is required")
	}
	if c.Namespace == "" {
		return fmt.Errorf("proxy namespace is required")
	}
	if len(c.Listeners) == 0 {
		return fmt.Errorf("at least one listener is required")
	}
	for i, listener := range c.Listeners {
		if listener.Port <= 0 || listener.Port > 65535 {
			return fmt.Errorf("invalid port for listener %d: %d", i, listener.Port)
		}
	}
	return nil
}

func LoadControlPlaneConfig() (*ControlPlaneConfig, error) {
	loader := NewLoader(ConfigTypeControlPlane, viper.GetString("config"))
	return loader.LoadControlPlaneConfig()
}

func LoadProxyConfig() (*ProxyConfig, error) {
	loader := NewLoader(ConfigTypeProxy, viper.GetString("config"))
	return loader.LoadProxyConfig()
}

func LoadConfig(configPath string) (*ProxyConfig, error) {
	loader := NewLoader(ConfigTypeProxy, configPath)
	return loader.LoadProxyConfig()
}
