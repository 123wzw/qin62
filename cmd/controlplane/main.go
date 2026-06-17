package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/lightmesh/lightmesh/pkg/common/logging"
	"github.com/lightmesh/lightmesh/pkg/config"
	corediscovery "github.com/lightmesh/lightmesh/pkg/discovery"
	"github.com/lightmesh/lightmesh/pkg/dashboard"
	"github.com/lightmesh/lightmesh/pkg/xds"
	"github.com/lightmesh/lightmesh/pkg/xds/cache"
	xdsdiscovery "github.com/lightmesh/lightmesh/pkg/xds/discovery"

	"github.com/oklog/run"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var (
	Version   = "1.0.0"
	GitCommit = "unknown"
	BuildTime = "unknown"
)

type ControlPlane struct {
	cfg            *config.ControlPlaneConfig
	logger         *logrus.Logger
	snapshotCache  *cache.SnapshotCache
	xdsServer      *xds.Server
	lds            *xds.LDS
	rds            *xds.RDS
	cds            *xds.CDS
	eds            *xds.EDS
	discovery      *xdsdiscovery.ServiceDiscoveryAdapter
	registry       corediscovery.Registry
	dashboard      *dashboard.Server
}

func main() {
	rootCmd := &cobra.Command{
		Use:   "controlplane",
		Short: "LightMesh xDS Control Plane",
		Long:  "LightMesh xDS Control Plane - manages service mesh configuration and distributes to proxies via xDS protocol",
		Version: fmt.Sprintf("Version: %s\nGit Commit: %s\nBuild Time: %s", Version, GitCommit, BuildTime),
		RunE:  runControlPlane,
	}

	rootCmd.PersistentFlags().StringP("config", "c", "", "Path to configuration file")
	rootCmd.PersistentFlags().StringP("log-level", "l", "info", "Log level (debug, info, warn, error, fatal)")
	rootCmd.PersistentFlags().String("xds-address", "0.0.0.0", "xDS server listen address")
	rootCmd.PersistentFlags().Int("xds-port", 18000, "xDS server listen port")
	rootCmd.PersistentFlags().String("metrics-address", "0.0.0.0", "Metrics server listen address")
	rootCmd.PersistentFlags().Int("metrics-port", 19090, "Metrics server listen port")
	rootCmd.PersistentFlags().String("registry-type", "static", "Service registry type (static, consul, k8s)")
	rootCmd.PersistentFlags().String("registry-address", "", "Service registry address")
	rootCmd.PersistentFlags().String("dashboard-address", "0.0.0.0", "Dashboard server listen address")
	rootCmd.PersistentFlags().Int("dashboard-port", 18080, "Dashboard server listen port")
	rootCmd.PersistentFlags().Bool("dashboard-enabled", true, "Enable dashboard web UI")

	viper.BindPFlag("config", rootCmd.PersistentFlags().Lookup("config"))
	viper.BindPFlag("log.level", rootCmd.PersistentFlags().Lookup("log-level"))
	viper.BindPFlag("xds.address", rootCmd.PersistentFlags().Lookup("xds-address"))
	viper.BindPFlag("xds.port", rootCmd.PersistentFlags().Lookup("xds-port"))
	viper.BindPFlag("metrics.address", rootCmd.PersistentFlags().Lookup("metrics-address"))
	viper.BindPFlag("metrics.port", rootCmd.PersistentFlags().Lookup("metrics-port"))
	viper.BindPFlag("registry.type", rootCmd.PersistentFlags().Lookup("registry-type"))
	viper.BindPFlag("registry.address", rootCmd.PersistentFlags().Lookup("registry-address"))
	viper.BindPFlag("dashboard.address", rootCmd.PersistentFlags().Lookup("dashboard-address"))
	viper.BindPFlag("dashboard.port", rootCmd.PersistentFlags().Lookup("dashboard-port"))
	viper.BindPFlag("dashboard.enabled", rootCmd.PersistentFlags().Lookup("dashboard-enabled"))

	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func runControlPlane(cmd *cobra.Command, args []string) error {
	if configFile := viper.GetString("config"); configFile != "" {
		viper.SetConfigFile(configFile)
		if err := viper.ReadInConfig(); err != nil {
			return fmt.Errorf("failed to read config file: %v", err)
		}
	}

	logger := logging.NewLogger(&logging.Config{
		Level:  viper.GetString("log.level"),
		Format: "json",
	})

	cp := &ControlPlane{
		logger: logger,
	}

	cfg, err := config.LoadControlPlaneConfig()
	if err != nil {
		logger.WithError(err).Warn("Failed to load control plane config, using defaults")
		cfg = config.DefaultControlPlaneConfig()
	}
	cp.cfg = cfg

	logger.Infof("Starting LightMesh xDS Control Plane v%s", Version)
	logger.Infof("Configuration loaded: xds=%s:%d, metrics=%s:%d, registry=%s",
		cfg.XDS.Address, cfg.XDS.Port,
		cfg.Metrics.Address, cfg.Metrics.Port,
		cfg.Registry.Type)

	if err := cp.initialize(); err != nil {
		return fmt.Errorf("failed to initialize control plane: %v", err)
	}

	return cp.run()
}

func (cp *ControlPlane) initialize() error {
	cp.logger.Info("Initializing control plane components")

	if err := cp.initRegistry(); err != nil {
		return fmt.Errorf("failed to initialize registry: %v", err)
	}

	cp.initCache()
	cp.initXDSComponents()
	cp.initServer()
	cp.initDiscoveryAdapter()
	cp.initDashboard()

	cp.logger.Info("Control plane components initialized successfully")
	return nil
}

func (cp *ControlPlane) initRegistry() error {
	cp.logger.Infof("Initializing service registry: type=%s", cp.cfg.Registry.Type)

	registryCfg := &corediscovery.RegistryConfig{
		Type:    cp.cfg.Registry.Type,
		Address: cp.cfg.Registry.Address,
		Options: cp.cfg.Registry.Options,
	}

	registry, err := corediscovery.NewRegistry(registryCfg)
	if err != nil {
		return fmt.Errorf("failed to create registry: %v", err)
	}

	cp.registry = registry
	cp.logger.Info("Service registry initialized successfully")
	return nil
}

func (cp *ControlPlane) initCache() {
	cp.logger.Info("Initializing snapshot cache")
	cp.snapshotCache = cache.NewSnapshotCache()
	cp.logger.Info("Snapshot cache initialized successfully")
}

func (cp *ControlPlane) initXDSComponents() {
	cp.logger.Info("Initializing xDS components")

	cp.lds = xds.NewLDS(cp.snapshotCache, cp.logger)
	cp.rds = xds.NewRDS(cp.snapshotCache, cp.logger)
	cp.cds = xds.NewCDS(cp.snapshotCache, cp.logger)
	cp.eds = xds.NewEDS(cp.snapshotCache, cp.logger)

	cp.logger.Info("xDS components initialized successfully")
}

func (cp *ControlPlane) initServer() {
	cp.logger.Infof("Initializing xDS server on %s:%d", cp.cfg.XDS.Address, cp.cfg.XDS.Port)

	serverCfg := &xds.ServerConfig{
		Address: cp.cfg.XDS.Address,
		Port:    cp.cfg.XDS.Port,
		Cache:   cp.snapshotCache,
	}

	cp.xdsServer = xds.NewServer(serverCfg, cp.lds, cp.rds, cp.cds, cp.eds, cp.logger)
	cp.logger.Info("xDS server initialized successfully")
}

func (cp *ControlPlane) initDiscoveryAdapter() {
	cp.logger.Info("Initializing service discovery adapter")

	adapterCfg := &xdsdiscovery.AdapterConfig{
		Registry:  cp.registry,
		XDSServer: cp.xdsServer,
		Cache:     cp.snapshotCache,
		Logger:    cp.logger,
	}

	cp.discovery = xdsdiscovery.NewServiceDiscoveryAdapter(adapterCfg)
	cp.logger.Info("Service discovery adapter initialized successfully")
}

func (cp *ControlPlane) initDashboard() {
	if !viper.GetBool("dashboard.enabled") {
		cp.logger.Info("Dashboard is disabled")
		return
	}

	cp.logger.Info("Initializing dashboard server")

	registryAdapter := dashboard.NewRegistryAdapter(cp.registry)

	metricsProvider := dashboard.NewPrometheusMetricsProvider(&dashboard.PrometheusMetricsConfig{
		Address: fmt.Sprintf("%s:%d", cp.cfg.Metrics.Address, cp.cfg.Metrics.Port),
	})

	serverCfg := &dashboard.ServerConfig{
		Address:         viper.GetString("dashboard.address"),
		Port:            viper.GetInt("dashboard.port"),
		Registry:        registryAdapter,
		MetricsProvider: metricsProvider,
		LogProvider:     nil,
	}

	cp.dashboard = dashboard.NewServer(serverCfg)
	cp.logger.Info("Dashboard server initialized successfully")
}

func (cp *ControlPlane) run() error {
	cp.logger.Info("Starting control plane services")

	var g run.Group

	{
		ctx, cancel := context.WithCancel(context.Background())
		g.Add(func() error {
			cp.logger.Info("Starting xDS server")
			if err := cp.xdsServer.Start(); err != nil {
				return fmt.Errorf("xDS server failed: %v", err)
			}
			<-ctx.Done()
			return nil
		}, func(err error) {
			cp.logger.Info("Stopping xDS server")
			cp.xdsServer.Stop()
			cancel()
		})
	}

	{
		ctx, cancel := context.WithCancel(context.Background())
		g.Add(func() error {
			cp.logger.Info("Starting service discovery adapter")
			if err := cp.discovery.Start(); err != nil {
				return fmt.Errorf("service discovery adapter failed: %v", err)
			}
			<-ctx.Done()
			return nil
		}, func(err error) {
			cp.logger.Info("Stopping service discovery adapter")
			cp.discovery.Stop()
			cancel()
		})
	}

	{
		metricsAddr := fmt.Sprintf("%s:%d", cp.cfg.Metrics.Address, cp.cfg.Metrics.Port)
		mux := http.NewServeMux()
		mux.Handle("/metrics", promhttp.Handler())
		mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			w.Write([]byte("OK"))
		})
		mux.HandleFunc("/ready", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			w.Write([]byte("READY"))
		})

		server := &http.Server{
			Addr:    metricsAddr,
			Handler: mux,
		}

		g.Add(func() error {
			cp.logger.Infof("Starting metrics server on %s", metricsAddr)
			if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
				return fmt.Errorf("metrics server failed: %v", err)
			}
			return nil
		}, func(err error) {
			cp.logger.Info("Stopping metrics server")
			shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer shutdownCancel()
			server.Shutdown(shutdownCtx)
		})
	}

	{
		if cp.dashboard != nil {
			g.Add(func() error {
				cp.logger.Infof("Starting dashboard server on %s:%d",
					viper.GetString("dashboard.address"),
					viper.GetInt("dashboard.port"))
				if err := cp.dashboard.Start(); err != nil {
					return fmt.Errorf("dashboard server failed: %v", err)
				}
				return nil
			}, func(err error) {
				cp.logger.Info("Stopping dashboard server")
				cp.dashboard.Stop()
			})
		}
	}

	{
		sigChan := make(chan os.Signal, 1)
		signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)

		g.Add(func() error {
			select {
			case sig := <-sigChan:
				cp.logger.Infof("Received signal: %s", sig)
				return fmt.Errorf("received signal: %s", sig)
			}
		}, func(err error) {
			cp.logger.Info("Stopping signal handler")
			signal.Stop(sigChan)
			close(sigChan)
		})
	}

	cp.logger.Info("All services started, control plane is running")

	if err := g.Run(); err != nil {
		cp.logger.WithError(err).Info("Control plane shutting down")
		return err
	}

	cp.logger.Info("Control plane shutdown complete")
	return nil
}
