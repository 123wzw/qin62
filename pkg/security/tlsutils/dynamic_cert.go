package tlsutils

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sirupsen/logrus"
)

type DynamicCertificate struct {
	mu               sync.RWMutex
	certFile         string
	keyFile          string
	caFile           string
	certificate      *tls.Certificate
	caCertPool       *x509.CertPool
	certExpiresAt    time.Time
	lastReload       time.Time
	reloadInterval   time.Duration
	logger           *logrus.Logger
	watchers         []CertChangeCallback
	watcherMu        sync.RWMutex
	fileWatchCancel  chan struct{}
	fileWatcherRunning int32
}

type CertChangeCallback func(cert *tls.Certificate, caPool *x509.CertPool)

type DynamicCertificateConfig struct {
	CertFile       string
	KeyFile        string
	CAFile         string
	ReloadInterval time.Duration
	Logger         *logrus.Logger
}

func NewDynamicCertificate(cfg DynamicCertificateConfig) (*DynamicCertificate, error) {
	if cfg.CertFile == "" || cfg.KeyFile == "" {
		return nil, fmt.Errorf("certificate and key file paths are required")
	}

	if cfg.ReloadInterval <= 0 {
		cfg.ReloadInterval = 1 * time.Hour
	}
	if cfg.Logger == nil {
		cfg.Logger = logrus.New()
	}

	dc := &DynamicCertificate{
		certFile:       cfg.CertFile,
		keyFile:        cfg.KeyFile,
		caFile:         cfg.CAFile,
		reloadInterval: cfg.ReloadInterval,
		logger:         cfg.Logger,
		watchers:       make([]CertChangeCallback, 0),
		fileWatchCancel: make(chan struct{}),
	}

	if err := dc.Reload(); err != nil {
		return nil, fmt.Errorf("initial certificate load failed: %w", err)
	}

	return dc, nil
}

func (dc *DynamicCertificate) Reload() error {
	dc.logger.Infof("reloading TLS certificates from disk: cert=%s, key=%s", dc.certFile, dc.keyFile)

	cert, err := tls.LoadX509KeyPair(dc.certFile, dc.keyFile)
	if err != nil {
		return fmt.Errorf("failed to load certificate: %w", err)
	}

	var caPool *x509.CertPool
	if dc.caFile != "" {
		caCert, err := os.ReadFile(dc.caFile)
		if err != nil {
			return fmt.Errorf("failed to read CA certificate: %w", err)
		}
		caPool = x509.NewCertPool()
		if !caPool.AppendCertsFromPEM(caCert) {
			return fmt.Errorf("failed to parse CA certificate")
		}
	}

	var expiresAt time.Time
	if len(cert.Certificate) > 0 {
		x509Cert, err := x509.ParseCertificate(cert.Certificate[0])
		if err == nil {
			expiresAt = x509Cert.NotAfter
			dc.logger.Infof("certificate expires at: %v (remaining: %v)",
				expiresAt.Format(time.RFC3339),
				time.Until(expiresAt).Round(time.Second))
		}
	}

	dc.mu.Lock()
	dc.certificate = &cert
	dc.caCertPool = caPool
	dc.lastReload = time.Now()
	dc.certExpiresAt = expiresAt
	dc.mu.Unlock()

	dc.notifyWatchers(&cert, caPool)

	dc.logger.Info("TLS certificates reloaded successfully")
	return nil
}

func (dc *DynamicCertificate) GetCertificate(chi *tls.ClientHelloInfo) (*tls.Certificate, error) {
	dc.mu.RLock()
	defer dc.mu.RUnlock()

	if dc.certificate == nil {
		return nil, fmt.Errorf("no certificate available")
	}

	if !dc.certExpiresAt.IsZero() && time.Now().After(dc.certExpiresAt) {
		dc.logger.Warn("current certificate has expired, triggering reload")
		go func() {
			if err := dc.Reload(); err != nil {
				dc.logger.Errorf("failed to reload expired certificate: %v", err)
			}
		}()
	}

	return dc.certificate, nil
}

func (dc *DynamicCertificate) GetClientCertificate(cri *tls.CertificateRequestInfo) (*tls.Certificate, error) {
	dc.mu.RLock()
	defer dc.mu.RUnlock()

	if dc.certificate == nil {
		return nil, fmt.Errorf("no client certificate available")
	}

	return dc.certificate, nil
}

func (dc *DynamicCertificate) GetRootCAs() *x509.CertPool {
	dc.mu.RLock()
	defer dc.mu.RUnlock()
	return dc.caCertPool
}

func (dc *DynamicCertificate) GetCertificateInfo() (time.Time, time.Time) {
	dc.mu.RLock()
	defer dc.mu.RUnlock()
	return dc.lastReload, dc.certExpiresAt
}

func (dc *DynamicCertificate) AddWatcher(cb CertChangeCallback) {
	dc.watcherMu.Lock()
	defer dc.watcherMu.Unlock()
	dc.watchers = append(dc.watchers, cb)
}

func (dc *DynamicCertificate) notifyWatchers(cert *tls.Certificate, caPool *x509.CertPool) {
	dc.watcherMu.RLock()
	watchers := make([]CertChangeCallback, len(dc.watchers))
	copy(watchers, dc.watchers)
	dc.watcherMu.RUnlock()

	for _, cb := range watchers {
		go func(callback CertChangeCallback) {
			defer func() {
				if r := recover(); r != nil {
					dc.logger.Errorf("certificate change watcher panic: %v", r)
				}
			}()
			callback(cert, caPool)
		}(cb)
	}
}

func (dc *DynamicCertificate) StartPeriodicReload(ctx context.Context) {
	if !atomic.CompareAndSwapInt32(&dc.fileWatcherRunning, 0, 1) {
		return
	}

	dc.logger.Infof("starting periodic certificate reload, interval: %v", dc.reloadInterval)

	ticker := time.NewTicker(dc.reloadInterval)
	go func() {
		defer ticker.Stop()
		defer atomic.StoreInt32(&dc.fileWatcherRunning, 0)

		for {
			select {
			case <-ctx.Done():
				dc.logger.Info("stopping periodic certificate reload")
				return
			case <-ticker.C:
				if err := dc.Reload(); err != nil {
					dc.logger.Errorf("periodic certificate reload failed: %v", err)
				}
			}
		}
	}()
}

func (dc *DynamicCertificate) ClientTLSConfig() *tls.Config {
	return &tls.Config{
		MinVersion:         tls.VersionTLS12,
		GetClientCertificate: dc.GetClientCertificate,
		RootCAs:            dc.GetRootCAs(),
	}
}

func (dc *DynamicCertificate) ServerTLSConfig() *tls.Config {
	return &tls.Config{
		MinVersion:     tls.VersionTLS12,
		GetCertificate: dc.GetCertificate,
		ClientCAs:      dc.GetRootCAs(),
		ClientAuth:     tls.VerifyClientCertIfGiven,
	}
}

func (dc *DynamicCertificate) Close() error {
	close(dc.fileWatchCancel)
	return nil
}
