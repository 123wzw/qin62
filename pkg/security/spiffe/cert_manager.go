package spiffe

import (
	"context"
	"crypto/x509"
	"fmt"
	"sync"
	"time"

	"github.com/sirupsen/logrus"
	"github.com/lightmesh/lightmesh/pkg/security/keymanager"
)

const (
	DefaultCertTTL     = 24 * time.Hour
	DefaultRotateInterval = 12 * time.Hour
)

type CertManagerConfig struct {
	TrustDomain      string
	CertTTL          time.Duration
	RotateInterval   time.Duration
	KeyAlgorithm     keymanager.KeyAlgorithm
	KeySize          int
	CA               *CertificateAuthority
	KeyStore         keymanager.KeyStore
}

type CertificateInfo struct {
	Cert           *x509.Certificate
	CertPEM        []byte
	KeyPEM         []byte
	SPIFFEID       string
	Namespace      string
	ServiceAccount string
	ExpiresAt      time.Time
	IssuedAt       time.Time
}

type CertManager struct {
	config        *CertManagerConfig
	logger        *logrus.Logger
	certs         map[string]*CertificateInfo
	mu            sync.RWMutex
	ctx           context.Context
	cancel        context.CancelFunc
	wg            sync.WaitGroup
	callbacks     map[string][]CertRotateCallback
	globalCbMu    sync.RWMutex
	globalCbs     []CertRotateCallback
}

type CertRotateCallback func(spiffeID string, certInfo *CertificateInfo)

func NewCertManager(cfg *CertManagerConfig, logger *logrus.Logger) (*CertManager, error) {
	if cfg == nil {
		return nil, fmt.Errorf("cert manager config is nil")
	}
	if cfg.CA == nil {
		return nil, fmt.Errorf("CA is required")
	}
	if cfg.KeyStore == nil {
		return nil, fmt.Errorf("key store is required")
	}

	if cfg.CertTTL == 0 {
		cfg.CertTTL = DefaultCertTTL
	}
	if cfg.RotateInterval == 0 {
		cfg.RotateInterval = DefaultRotateInterval
	}
	if cfg.TrustDomain == "" {
		cfg.TrustDomain = cfg.CA.TrustDomain()
	}

	if logger == nil {
		logger = logrus.New()
	}

	ctx, cancel := context.WithCancel(context.Background())

	return &CertManager{
		config:    cfg,
		logger:    logger,
		certs:     make(map[string]*CertificateInfo),
		ctx:       ctx,
		cancel:    cancel,
		callbacks: make(map[string][]CertRotateCallback),
		globalCbs: make([]CertRotateCallback, 0),
	}, nil
}

func (cm *CertManager) AddRotateCallback(spiffeID string, cb CertRotateCallback) {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	cm.callbacks[spiffeID] = append(cm.callbacks[spiffeID], cb)
}

func (cm *CertManager) AddGlobalRotateCallback(cb CertRotateCallback) {
	cm.globalCbMu.Lock()
	defer cm.globalCbMu.Unlock()
	cm.globalCbs = append(cm.globalCbs, cb)
}

func (cm *CertManager) notifyRotate(spiffeID string, certInfo *CertificateInfo) {
	cm.mu.RLock()
	cbs := make([]CertRotateCallback, len(cm.callbacks[spiffeID]))
	copy(cbs, cm.callbacks[spiffeID])
	cm.mu.RUnlock()

	cm.globalCbMu.RLock()
	globalCbs := make([]CertRotateCallback, len(cm.globalCbs))
	copy(globalCbs, cm.globalCbs)
	cm.globalCbMu.RUnlock()

	for _, cb := range cbs {
		go func(callback CertRotateCallback) {
			defer func() {
				if r := recover(); r != nil {
					cm.logger.Errorf("cert rotate callback panic: %v", r)
				}
			}()
			callback(spiffeID, certInfo)
		}(cb)
	}

	for _, cb := range globalCbs {
		go func(callback CertRotateCallback) {
			defer func() {
				if r := recover(); r != nil {
					cm.logger.Errorf("global cert rotate callback panic: %v", r)
				}
			}()
			callback(spiffeID, certInfo)
		}(cb)
	}
}

func (cm *CertManager) IssueCertificate(namespace, serviceAccount string, dnsNames []string) (*CertificateInfo, error) {
	spiffeID := GenerateSPIFFEID(cm.config.TrustDomain, namespace, serviceAccount)

	cm.mu.RLock()
	if existing, ok := cm.certs[spiffeID]; ok {
		if time.Until(existing.ExpiresAt) > cm.config.RotateInterval {
			cm.mu.RUnlock()
			return existing, nil
		}
	}
	cm.mu.RUnlock()

	csrCfg := &CSRConfig{
		TrustDomain:    cm.config.TrustDomain,
		Namespace:      namespace,
		ServiceAccount: serviceAccount,
		DNSNames:       dnsNames,
		KeyAlgorithm:   cm.config.KeyAlgorithm,
		KeySize:        cm.config.KeySize,
	}

	csrResp, err := GenerateCSR(csrCfg)
	if err != nil {
		return nil, fmt.Errorf("generate CSR failed: %w", err)
	}

	csr, err := ParseCSR(csrResp.CSRPEM)
	if err != nil {
		return nil, fmt.Errorf("parse CSR failed: %w", err)
	}

	cert, err := cm.config.CA.SignCertificate(csr, cm.config.CertTTL, false)
	if err != nil {
		return nil, fmt.Errorf("sign certificate failed: %w", err)
	}

	keyPEM, err := EncodeKeyToPEM(csrResp.Key)
	if err != nil {
		return nil, fmt.Errorf("encode key failed: %w", err)
	}

	certInfo := &CertificateInfo{
		Cert:           cert,
		CertPEM:        EncodeCertToPEM(cert),
		KeyPEM:         keyPEM,
		SPIFFEID:       spiffeID,
		Namespace:      namespace,
		ServiceAccount: serviceAccount,
		ExpiresAt:      cert.NotAfter,
		IssuedAt:       cert.NotBefore,
	}

	cm.mu.Lock()
	cm.certs[spiffeID] = certInfo
	cm.mu.Unlock()

	if err := cm.config.KeyStore.Store(spiffeID, keyPEM); err != nil {
		cm.logger.Errorf("store key for %s failed: %v", spiffeID, err)
	}

	return certInfo, nil
}

func (cm *CertManager) GetCertificate(spiffeID string) (*CertificateInfo, bool) {
	cm.mu.RLock()
	defer cm.mu.RUnlock()
	cert, ok := cm.certs[spiffeID]
	return cert, ok
}

func (cm *CertManager) GetCertificateByNamespace(namespace, serviceAccount string) (*CertificateInfo, bool) {
	spiffeID := GenerateSPIFFEID(cm.config.TrustDomain, namespace, serviceAccount)
	return cm.GetCertificate(spiffeID)
}

func (cm *CertManager) RotateCertificate(spiffeID string) (*CertificateInfo, error) {
	cm.mu.RLock()
	existing, ok := cm.certs[spiffeID]
	if !ok {
		cm.mu.RUnlock()
		return nil, fmt.Errorf("certificate not found for %s", spiffeID)
	}
	cm.mu.RUnlock()

	newCert, err := cm.IssueCertificate(existing.Namespace, existing.ServiceAccount, nil)
	if err != nil {
		return nil, err
	}

	cm.logger.Infof("certificate rotated successfully for %s, notifying listeners", spiffeID)
	cm.notifyRotate(spiffeID, newCert)

	return newCert, nil
}

func (cm *CertManager) RemoveCertificate(spiffeID string) {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	delete(cm.certs, spiffeID)

	if err := cm.config.KeyStore.Delete(spiffeID); err != nil {
		cm.logger.Errorf("delete key for %s failed: %v", spiffeID, err)
	}
}

func (cm *CertManager) StartRotation(ctx context.Context) {
	cm.wg.Add(1)
	go cm.rotationLoop()
}

func (cm *CertManager) rotationLoop() {
	defer cm.wg.Done()

	ticker := time.NewTicker(cm.config.RotateInterval)
	defer ticker.Stop()

	for {
		select {
		case <-cm.ctx.Done():
			cm.logger.Info("certificate rotation stopped")
			return
		case <-ticker.C:
			cm.rotateExpiringCertificates()
		}
	}
}

func (cm *CertManager) rotateExpiringCertificates() {
	cm.mu.RLock()
	ids := make([]string, 0, len(cm.certs))
	for id := range cm.certs {
		ids = append(ids, id)
	}
	cm.mu.RUnlock()

	now := time.Now()
	for _, spiffeID := range ids {
		cm.mu.RLock()
		certInfo, ok := cm.certs[spiffeID]
		cm.mu.RUnlock()

		if !ok {
			continue
		}

		timeLeft := time.Until(certInfo.ExpiresAt)
		if timeLeft <= cm.config.RotateInterval {
			cm.logger.Infof("rotating certificate for %s (expires in %v)", spiffeID, timeLeft)

			newCert, err := cm.RotateCertificate(spiffeID)
			if err != nil {
				cm.logger.Errorf("rotate certificate for %s failed: %v", spiffeID, err)
				continue
			}

			cm.logger.Infof("certificate rotated for %s, new expiry: %v",
				spiffeID, newCert.ExpiresAt.Sub(now))
		}
	}
}

func (cm *CertManager) ListCertificates() []*CertificateInfo {
	cm.mu.RLock()
	defer cm.mu.RUnlock()

	certs := make([]*CertificateInfo, 0, len(cm.certs))
	for _, cert := range cm.certs {
		certs = append(certs, cert)
	}
	return certs
}

func (cm *CertManager) VerifyCertificate(cert *x509.Certificate) (*SPIFFEID, error) {
	valid, err := cm.config.CA.VerifyCertificate(cert)
	if err != nil {
		return nil, err
	}
	if !valid {
		return nil, fmt.Errorf("certificate verification failed")
	}

	return ValidateCertSPIFFEID(cert, cm.config.TrustDomain)
}

func (cm *CertManager) GetTrustBundle() []byte {
	bundle := cm.config.CA.GetCABundle()
	result := make([]byte, 0)
	if bundle.RootCertPEM != nil {
		result = append(result, bundle.RootCertPEM...)
	}
	if bundle.IntermediateCertPEM != nil {
		result = append(result, '\n')
		result = append(result, bundle.IntermediateCertPEM...)
	}
	return result
}

func (cm *CertManager) Close() error {
	cm.cancel()
	cm.wg.Wait()
	return nil
}
