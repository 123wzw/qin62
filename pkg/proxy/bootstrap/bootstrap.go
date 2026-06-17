package bootstrap

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/lightmesh/lightmesh/pkg/common/logging"
	"github.com/lightmesh/lightmesh/pkg/config"
	"github.com/lightmesh/lightmesh/pkg/proxy"
	"github.com/oklog/run"
)

type Bootstrap struct {
	proxy       proxy.Proxy
	configPath  string
	logger      *logging.Logger
	config      *config.ProxyConfig
	configWatcher *ConfigWatcher
}

type BootstrapConfig struct {
	ConfigPath       string
	NodeID           string
	ControlPlaneAddr string
	MetricsAddr      string
	LogLevel         string
}

func NewBootstrap(cfg BootstrapConfig) (*Bootstrap, error) {
	if cfg.LogLevel != "" {
		logging.SetLevel(cfg.LogLevel)
	}

	logger := logging.Default().WithField("component", "bootstrap")

	b := &Bootstrap{
		configPath: cfg.ConfigPath,
		logger:     logger,
	}

	if cfg.ConfigPath != "" {
		proxyConfig, err := config.LoadConfig(cfg.ConfigPath)
		if err != nil {
			return nil, fmt.Errorf("failed to load config: %w", err)
		}
		b.config = proxyConfig
		logger.Infof("Loaded configuration from %s", cfg.ConfigPath)
	}

	proxyCfg := proxy.SidecarProxyConfig{
		Name:             "dataplane-sidecar",
		Namespace:        "default",
		NodeID:           cfg.NodeID,
		ControlPlaneAddr: cfg.ControlPlaneAddr,
		MetricsAddr:      cfg.MetricsAddr,
		InitialConfig:    b.config,
	}

	sidecarProxy, err := proxy.NewSidecarProxy(proxyCfg)
	if err != nil {
		return nil, fmt.Errorf("failed to create sidecar proxy: %w", err)
	}
	b.proxy = sidecarProxy

	if cfg.ConfigPath != "" {
		b.configWatcher = NewConfigWatcher(cfg.ConfigPath, b.onConfigChange)
	}

	return b, nil
}

func (b *Bootstrap) Run() error {
	b.logger.Info("Starting data plane proxy")

	var g run.Group

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	g.Add(func() error {
		return b.proxy.Start(ctx)
	}, func(err error) {
		b.logger.WithError(err).Warn("Proxy startup error")
		cancel()
	})

	if b.configWatcher != nil {
		g.Add(func() error {
			return b.configWatcher.Start(ctx)
		}, func(err error) {
			b.logger.WithError(err).Warn("Config watcher error")
		})
	}

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)

	g.Add(func() error {
		select {
		case sig := <-sigChan:
			b.logger.Infof("Received signal: %s", sig)
			return fmt.Errorf("received signal %s", sig)
		case <-ctx.Done():
			return ctx.Err()
		}
	}, func(err error) {
		b.logger.Info("Shutting down...")
		cancel()
	})

	g.Add(func() error {
		<-ctx.Done()
		b.logger.Info("Stopping data plane proxy")
		if err := b.proxy.Stop(); err != nil {
			b.logger.WithError(err).Error("Failed to stop proxy")
		}
		return nil
	}, func(err error) {
	})

	if err := g.Run(); err != nil {
		b.logger.WithError(err).Error("Proxy exited with error")
		return err
	}

	b.logger.Info("Data plane proxy stopped gracefully")
	return nil
}

func (b *Bootstrap) onConfigChange(newConfig *config.ProxyConfig) {
	b.logger.Info("Configuration changed, applying updates")
	b.config = newConfig

	listeners := b.proxy.GetXDSClient().GetCache().GetListeners()
	for _, l := range listeners {
		if err := b.proxy.AddListener(l); err != nil {
			b.logger.WithError(err).Errorf("Failed to update listener %s", l.Name)
		}
	}
}

func (b *Bootstrap) GetProxy() proxy.Proxy {
	return b.proxy
}

func (b *Bootstrap) GetConfig() *config.ProxyConfig {
	return b.config
}
