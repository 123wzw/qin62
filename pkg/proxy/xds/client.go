package xds

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cenkalti/backoff/v4"
	"github.com/lightmesh/lightmesh/pkg/common/logging"
	"github.com/lightmesh/lightmesh/pkg/config"
	"github.com/lightmesh/lightmesh/pkg/security/tlsutils"
	"google.golang.org/grpc"
	"google.golang.org/grpc/backoff"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type XDSClient interface {
	Start(ctx context.Context) error
	Stop() error
	SubscribeListeners(nodeID string) error
	SubscribeRoutes(nodeID string) error
	SubscribeClusters(nodeID string) error
	SubscribeEndpoints(nodeID string, clusterNames []string) error
	GetCache() ConfigCache
	OnReconnect(callback func())
	IsConnected() bool
}

type streamInfo struct {
	cancel context.CancelFunc
	subs   []string
}

type GRPCClient struct {
	mu                 sync.Mutex
	conn               *grpc.ClientConn
	cache              ConfigCache
	controlPlane       string
	nodeID             string
	cluster            string
	tlsConfig          *config.TLSConfig
	dynamicCert        *tlsutils.DynamicCertificate
	logger             *logging.Logger
	reconnectBackoff   backoff.BackOff
	streams            map[string]*streamInfo
	cancelFuncs        map[string]context.CancelFunc
	ctx                context.Context
	cancel             context.CancelFunc
	wg                 sync.WaitGroup
	connected          int32
	connecting         int32
	reconnectCbs       []func()
	reconnectCbMu      sync.RWMutex
	connectionVersion  int64
	certChangeCancel   context.CancelFunc
}

type GRPCClientConfig struct {
	ControlPlaneAddress string
	NodeID              string
	Cluster             string
	TLSConfig           *config.TLSConfig
	Cache               ConfigCache
}

func NewGRPCClient(cfg GRPCClientConfig) *GRPCClient {
	b := backoff.NewExponentialBackOff()
	b.MaxElapsedTime = 0
	b.InitialInterval = 1 * time.Second
	b.MaxInterval = 30 * time.Second

	if cfg.Cache == nil {
		cfg.Cache = NewMemoryCache()
	}

	ctx, cancel := context.WithCancel(context.Background())

	return &GRPCClient{
		controlPlane:     cfg.ControlPlaneAddress,
		nodeID:           cfg.NodeID,
		cluster:          cfg.Cluster,
		tlsConfig:        cfg.TLSConfig,
		cache:            cfg.Cache,
		logger:           logging.Default().WithField("component", "xds-client"),
		reconnectBackoff: b,
		streams:          make(map[string]*streamInfo),
		cancelFuncs:      make(map[string]context.CancelFunc),
		ctx:              ctx,
		cancel:           cancel,
		reconnectCbs:     make([]func(), 0),
	}
}

func (c *GRPCClient) Start(ctx context.Context) error {
	c.logger.Infof("Starting XDS client, connecting to control plane at %s", c.controlPlane)

	if err := c.initDynamicCert(ctx); err != nil {
		return fmt.Errorf("failed to init dynamic certificate: %w", err)
	}

	if err := c.connect(ctx); err != nil {
		c.logger.Errorf("Initial connection failed, will retry in background: %v", err)
		go c.runReconnectLoop()
		return nil
	}

	go c.runReconnectLoop()
	return nil
}

func (c *GRPCClient) initDynamicCert(ctx context.Context) error {
	if c.tlsConfig == nil || !c.tlsConfig.Enabled {
		return nil
	}
	if c.tlsConfig.CertificateFile == "" || c.tlsConfig.PrivateKeyFile == "" {
		return nil
	}

	certCtx, cancel := context.WithCancel(ctx)
	c.certChangeCancel = cancel

	dc, err := tlsutils.NewDynamicCertificate(tlsutils.DynamicCertificateConfig{
		CertFile:       c.tlsConfig.CertificateFile,
		KeyFile:        c.tlsConfig.PrivateKeyFile,
		CAFile:         c.tlsConfig.CACertificateFile,
		ReloadInterval: 30 * time.Minute,
	})
	if err != nil {
		return fmt.Errorf("failed to create dynamic certificate: %w", err)
	}

	c.dynamicCert = dc

	c.dynamicCert.AddWatcher(func(cert *tls.Certificate, caPool *x509.CertPool) {
		c.logger.Info("Certificate rotated, triggering gRPC connection refresh")
		go c.triggerReconnect()
	})

	c.dynamicCert.StartPeriodicReload(certCtx)

	c.logger.Info("Dynamic certificate loader initialized")
	return nil
}

func (c *GRPCClient) connect(ctx context.Context) error {
	if !atomic.CompareAndSwapInt32(&c.connecting, 0, 1) {
		c.logger.Debug("Connection already in progress, skipping")
		return nil
	}
	defer atomic.StoreInt32(&c.connecting, 0)

	c.logger.Infof("Connecting to control plane: %s", c.controlPlane)

	dialOpts := c.buildDialOptions()

	var err error
	newConn, err := grpc.DialContext(ctx, c.controlPlane, dialOpts...)
	if err != nil {
		return fmt.Errorf("failed to dial control plane: %w", err)
	}

	c.mu.Lock()
	oldConn := c.conn
	c.conn = newConn
	c.connectionVersion++
	version := c.connectionVersion
	c.mu.Unlock()

	if oldConn != nil {
		c.logger.Info("Closing old gRPC connection")
		if err := oldConn.Close(); err != nil {
			c.logger.Warnf("Failed to close old connection: %v", err)
		}
	}

	atomic.StoreInt32(&c.connected, 1)
	c.logger.Infof("Successfully connected to control plane (connection version: %d)", version)

	c.reconnectBackoff.Reset()
	c.notifyReconnect()
	c.resubscribeAllStreams(ctx)

	return nil
}

func (c *GRPCClient) buildDialOptions() []grpc.DialOption {
	var dialOpts []grpc.DialOption

	backoffConfig := backoff.Config{
		BaseDelay:  1.0 * time.Second,
		Multiplier: 1.6,
		Jitter:     0.2,
		MaxDelay:   30 * time.Second,
	}
	dialOpts = append(dialOpts, grpc.WithConnectParams(grpc.ConnectParams{
		Backoff: backoffConfig,
		MinConnectTimeout: 5 * time.Second,
	}))

	dialOpts = append(dialOpts, grpc.WithKeepaliveParams(keepalive.ClientParameters{
		Time:                30 * time.Second,
		Timeout:             10 * time.Second,
		PermitWithoutStream: true,
	}))

	if c.tlsConfig != nil && c.tlsConfig.Enabled {
		if c.dynamicCert != nil {
			c.logger.Info("Using dynamic TLS certificate (supports hot reload)")
			tlsConf := &tls.Config{
				MinVersion:         tls.VersionTLS12,
				InsecureSkipVerify: c.tlsConfig.InsecureSkipVerify,
				GetClientCertificate: c.dynamicCert.GetClientCertificate,
				RootCAs:            c.dynamicCert.GetRootCAs(),
			}
			dialOpts = append(dialOpts, grpc.WithTransportCredentials(credentials.NewTLS(tlsConf)))
		} else {
			tlsConf, err := c.buildStaticTLSConfig()
			if err != nil {
				c.logger.Errorf("Failed to build TLS config, falling back to insecure: %v", err)
				dialOpts = append(dialOpts, grpc.WithTransportCredentials(insecure.NewCredentials()))
			} else {
				dialOpts = append(dialOpts, grpc.WithTransportCredentials(credentials.NewTLS(tlsConf)))
				c.logger.Info("Using static TLS for control plane connection")
			}
		}
	} else {
		dialOpts = append(dialOpts, grpc.WithTransportCredentials(insecure.NewCredentials()))
		c.logger.Warn("Using insecure connection to control plane")
	}

	return dialOpts
}

func (c *GRPCClient) buildStaticTLSConfig() (*tls.Config, error) {
	tlsConf := &tls.Config{
		InsecureSkipVerify: c.tlsConfig.InsecureSkipVerify,
		MinVersion:         tls.VersionTLS12,
	}

	if c.tlsConfig.CACertificateFile != "" {
		caCert, err := os.ReadFile(c.tlsConfig.CACertificateFile)
		if err != nil {
			return nil, fmt.Errorf("failed to read CA certificate: %w", err)
		}
		caCertPool := x509.NewCertPool()
		if !caCertPool.AppendCertsFromPEM(caCert) {
			return nil, fmt.Errorf("failed to parse CA certificate")
		}
		tlsConf.RootCAs = caCertPool
	}

	if c.tlsConfig.CertificateFile != "" && c.tlsConfig.PrivateKeyFile != "" {
		cert, err := tls.LoadX509KeyPair(c.tlsConfig.CertificateFile, c.tlsConfig.PrivateKeyFile)
		if err != nil {
			return nil, fmt.Errorf("failed to load client certificate: %w", err)
		}
		tlsConf.Certificates = []tls.Certificate{cert}
	}

	return tlsConf, nil
}

func (c *GRPCClient) runReconnectLoop() {
	c.wg.Add(1)
	defer c.wg.Done()

	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-c.ctx.Done():
			c.logger.Info("Reconnect loop stopping")
			return
		case <-ticker.C:
			if atomic.LoadInt32(&c.connected) == 0 && atomic.LoadInt32(&c.connecting) == 0 {
				c.logger.Warn("Detected disconnected state, attempting reconnection")
				c.attemptReconnectWithBackoff()
			}
		}
	}
}

func (c *GRPCClient) attemptReconnectWithBackoff() {
	c.mu.Lock()
	operation := func() error {
		if c.ctx.Err() != nil {
			return backoff.Permanent(c.ctx.Err())
		}
		return c.connect(c.ctx)
	}

	notify := func(err error, d time.Duration) {
		c.logger.Warnf("Reconnect attempt failed: %v, next retry in %v", err, d.Round(time.Millisecond))
	}

	if err := backoff.RetryNotify(operation, c.reconnectBackoff, notify); err != nil {
		c.logger.Errorf("Giving up reconnect attempts: %v", err)
	}
	c.mu.Unlock()
}

func (c *GRPCClient) triggerReconnect() {
	atomic.StoreInt32(&c.connected, 0)
	c.attemptReconnectWithBackoff()
}

func (c *GRPCClient) handleStreamDisconnect(streamType string, err error) {
	if c.ctx.Err() != nil {
		return
	}

	if st, ok := status.FromError(err); ok {
		c.logger.Warnf("%s stream disconnected with code=%s: %v", streamType, st.Code(), err)
	} else {
		c.logger.Warnf("%s stream disconnected: %v", streamType, err)
	}

	atomic.StoreInt32(&c.connected, 0)
}

func (c *GRPCClient) resubscribeAllStreams(ctx context.Context) {
	c.logger.Info("Resubscribing all XDS streams after reconnect")
	c.mu.Lock()
	streamTypes := make([]string, 0, len(c.streams))
	for t := range c.streams {
		streamTypes = append(streamTypes, t)
	}
	c.mu.Unlock()

	for _, streamType := range streamTypes {
		c.logger.Infof("Resubscribing stream: %s", streamType)
		switch streamType {
		case "lds":
			if err := c.SubscribeListeners(c.nodeID); err != nil {
				c.logger.Errorf("Failed to resubscribe LDS: %v", err)
			}
		case "rds":
			if err := c.SubscribeRoutes(c.nodeID); err != nil {
				c.logger.Errorf("Failed to resubscribe RDS: %v", err)
			}
		case "cds":
			if err := c.SubscribeClusters(c.nodeID); err != nil {
				c.logger.Errorf("Failed to resubscribe CDS: %v", err)
			}
		case "eds":
			c.mu.Lock()
			info, ok := c.streams["eds"]
			c.mu.Unlock()
			if ok {
				if err := c.SubscribeEndpoints(c.nodeID, info.subs); err != nil {
					c.logger.Errorf("Failed to resubscribe EDS: %v", err)
				}
			}
		}
	}
	c.logger.Info("All XDS streams resubscribed")
}

func (c *GRPCClient) Stop() error {
	c.logger.Info("Stopping XDS client")

	c.cancel()

	c.mu.Lock()
	for _, info := range c.streams {
		if info.cancel != nil {
			info.cancel()
		}
	}
	for _, cancel := range c.cancelFuncs {
		if cancel != nil {
			cancel()
		}
	}

	if c.certChangeCancel != nil {
		c.certChangeCancel()
	}
	if c.dynamicCert != nil {
		c.dynamicCert.Close()
	}

	if c.conn != nil {
		if err := c.conn.Close(); err != nil {
			c.logger.Errorf("Failed to close connection: %v", err)
		}
	}
	c.mu.Unlock()

	c.wg.Wait()
	atomic.StoreInt32(&c.connected, 0)

	c.logger.Info("XDS client stopped")
	return nil
}

func (c *GRPCClient) GetCache() ConfigCache {
	return c.cache
}

func (c *GRPCClient) OnReconnect(callback func()) {
	c.reconnectCbMu.Lock()
	defer c.reconnectCbMu.Unlock()
	c.reconnectCbs = append(c.reconnectCbs, callback)
}

func (c *GRPCClient) notifyReconnect() {
	c.reconnectCbMu.RLock()
	cbs := make([]func(), len(c.reconnectCbs))
	copy(cbs, c.reconnectCbs)
	c.reconnectCbMu.RUnlock()

	for _, cb := range cbs {
		go func(callback func()) {
			defer func() {
				if r := recover(); r != nil {
					c.logger.Errorf("reconnect callback panic: %v", r)
				}
			}()
			callback()
		}(cb)
	}
}

func (c *GRPCClient) IsConnected() bool {
	return atomic.LoadInt32(&c.connected) == 1
}

func (c *GRPCClient) createOutgoingContext(ctx context.Context) context.Context {
	md := metadata.New(map[string]string{
		"x-envoy-node-id":      c.nodeID,
		"x-envoy-node-cluster": c.cluster,
	})
	return metadata.NewOutgoingContext(ctx, md)
}

func (c *GRPCClient) registerCancel(key string, cancel context.CancelFunc) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if existing, ok := c.cancelFuncs[key]; ok {
		existing()
	}
	c.cancelFuncs[key] = cancel
}

func (c *GRPCClient) unregisterCancel(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if cancel, ok := c.cancelFuncs[key]; ok {
		cancel()
		delete(c.cancelFuncs, key)
	}
}

func (c *GRPCClient) getConn() *grpc.ClientConn {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.conn
}
