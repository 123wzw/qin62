package spiffe

import (
	"testing"
	"time"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/lightmesh/lightmesh/pkg/security/keymanager"
)

func TestNewCertManager(t *testing.T) {
	t.Run("create with valid config", func(t *testing.T) {
		ca, err := NewCertificateAuthority(NewCAConfig())
		assert.NoError(t, err)

		keyStore := keymanager.NewMemoryKeyStore()
		logger := logrus.New()

		cm, err := NewCertManager(&CertManagerConfig{
			TrustDomain:    "example.org",
			CertTTL:        24 * time.Hour,
			RotateInterval: 12 * time.Hour,
			KeyAlgorithm:   keymanager.ECDSA,
			KeySize:        256,
			CA:             ca,
			KeyStore:       keyStore,
		}, logger)

		assert.NoError(t, err)
		assert.NotNil(t, cm)
	})

	t.Run("nil config", func(t *testing.T) {
		cm, err := NewCertManager(nil, nil)
		assert.Error(t, err)
		assert.Nil(t, cm)
		assert.Contains(t, err.Error(), "config is nil")
	})

	t.Run("nil CA", func(t *testing.T) {
		keyStore := keymanager.NewMemoryKeyStore()

		cm, err := NewCertManager(&CertManagerConfig{
			KeyStore: keyStore,
		}, nil)

		assert.Error(t, err)
		assert.Nil(t, cm)
		assert.Contains(t, err.Error(), "CA is required")
	})

	t.Run("nil key store", func(t *testing.T) {
		ca, err := NewCertificateAuthority(NewCAConfig())
		assert.NoError(t, err)

		cm, err := NewCertManager(&CertManagerConfig{
			CA: ca,
		}, nil)

		assert.Error(t, err)
		assert.Nil(t, cm)
		assert.Contains(t, err.Error(), "key store is required")
	})

	t.Run("use default values", func(t *testing.T) {
		ca, err := NewCertificateAuthority(NewCAConfig())
		assert.NoError(t, err)

		keyStore := keymanager.NewMemoryKeyStore()

		cm, err := NewCertManager(&CertManagerConfig{
			CA:       ca,
			KeyStore: keyStore,
		}, nil)

		assert.NoError(t, err)
		assert.NotNil(t, cm)
	})
}

func TestCertManager_IssueCertificate(t *testing.T) {
	t.Run("issue new certificate", func(t *testing.T) {
		ca, _ := NewCertificateAuthority(NewCAConfig())
		keyStore := keymanager.NewMemoryKeyStore()
		cm, _ := NewCertManager(&CertManagerConfig{
			TrustDomain: "example.org",
			CertTTL:     24 * time.Hour,
			CA:          ca,
			KeyStore:    keyStore,
		}, nil)

		certInfo, err := cm.IssueCertificate("default", "my-service", nil)
		assert.NoError(t, err)
		assert.NotNil(t, certInfo)
		assert.Equal(t, "spiffe://example.org/ns/default/sa/my-service", certInfo.SPIFFEID)
		assert.Equal(t, "default", certInfo.Namespace)
		assert.Equal(t, "my-service", certInfo.ServiceAccount)
		assert.NotNil(t, certInfo.Cert)
		assert.NotEmpty(t, certInfo.CertPEM)
		assert.NotEmpty(t, certInfo.KeyPEM)
	})

	t.Run("issue certificate with DNS names", func(t *testing.T) {
		ca, _ := NewCertificateAuthority(NewCAConfig())
		keyStore := keymanager.NewMemoryKeyStore()
		cm, _ := NewCertManager(&CertManagerConfig{
			TrustDomain: "example.org",
			CA:          ca,
			KeyStore:    keyStore,
		}, nil)

		dnsNames := []string{"myservice.default.svc.cluster.local"}
		certInfo, err := cm.IssueCertificate("default", "my-service", dnsNames)
		assert.NoError(t, err)
		assert.NotNil(t, certInfo)
		assert.Contains(t, certInfo.Cert.DNSNames, "myservice.default.svc.cluster.local")
	})

	t.Run("reuse existing valid certificate", func(t *testing.T) {
		ca, _ := NewCertificateAuthority(NewCAConfig())
		keyStore := keymanager.NewMemoryKeyStore()
		cm, _ := NewCertManager(&CertManagerConfig{
			TrustDomain:    "example.org",
			CertTTL:        24 * time.Hour,
			RotateInterval: 12 * time.Hour,
			CA:             ca,
			KeyStore:       keyStore,
		}, nil)

		cert1, err := cm.IssueCertificate("default", "my-service", nil)
		assert.NoError(t, err)

		cert2, err := cm.IssueCertificate("default", "my-service", nil)
		assert.NoError(t, err)

		assert.Equal(t, cert1.Cert.SerialNumber, cert2.Cert.SerialNumber)
	})

	t.Run("store key in key store", func(t *testing.T) {
		ca, _ := NewCertificateAuthority(NewCAConfig())
		keyStore := keymanager.NewMemoryKeyStore()
		cm, _ := NewCertManager(&CertManagerConfig{
			TrustDomain: "example.org",
			CA:          ca,
			KeyStore:    keyStore,
		}, nil)

		_, err := cm.IssueCertificate("default", "my-service", nil)
		assert.NoError(t, err)

		spiffeID := "spiffe://example.org/ns/default/sa/my-service"
		exists, err := keyStore.Exists(spiffeID)
		assert.NoError(t, err)
		assert.True(t, exists)
	})
}

func TestCertManager_GetCertificate(t *testing.T) {
	t.Run("get existing certificate", func(t *testing.T) {
		ca, _ := NewCertificateAuthority(NewCAConfig())
		keyStore := keymanager.NewMemoryKeyStore()
		cm, _ := NewCertManager(&CertManagerConfig{
			TrustDomain: "example.org",
			CA:          ca,
			KeyStore:    keyStore,
		}, nil)

		_, err := cm.IssueCertificate("default", "my-service", nil)
		assert.NoError(t, err)

		spiffeID := "spiffe://example.org/ns/default/sa/my-service"
		certInfo, ok := cm.GetCertificate(spiffeID)
		assert.True(t, ok)
		assert.NotNil(t, certInfo)
		assert.Equal(t, spiffeID, certInfo.SPIFFEID)
	})

	t.Run("get non-existent certificate", func(t *testing.T) {
		ca, _ := NewCertificateAuthority(NewCAConfig())
		keyStore := keymanager.NewMemoryKeyStore()
		cm, _ := NewCertManager(&CertManagerConfig{
			TrustDomain: "example.org",
			CA:          ca,
			KeyStore:    keyStore,
		}, nil)

		certInfo, ok := cm.GetCertificate("spiffe://example.org/ns/default/sa/nonexistent")
		assert.False(t, ok)
		assert.Nil(t, certInfo)
	})
}

func TestCertManager_GetCertificateByNamespace(t *testing.T) {
	t.Run("get certificate by namespace and service account", func(t *testing.T) {
		ca, _ := NewCertificateAuthority(NewCAConfig())
		keyStore := keymanager.NewMemoryKeyStore()
		cm, _ := NewCertManager(&CertManagerConfig{
			TrustDomain: "example.org",
			CA:          ca,
			KeyStore:    keyStore,
		}, nil)

		_, err := cm.IssueCertificate("default", "my-service", nil)
		assert.NoError(t, err)

		certInfo, ok := cm.GetCertificateByNamespace("default", "my-service")
		assert.True(t, ok)
		assert.NotNil(t, certInfo)
	})
}

func TestCertManager_RotateCertificate(t *testing.T) {
	t.Run("rotate existing certificate", func(t *testing.T) {
		ca, _ := NewCertificateAuthority(NewCAConfig())
		keyStore := keymanager.NewMemoryKeyStore()
		cm, _ := NewCertManager(&CertManagerConfig{
			TrustDomain: "example.org",
			CertTTL:     24 * time.Hour,
			CA:          ca,
			KeyStore:    keyStore,
		}, nil)

		cert1, err := cm.IssueCertificate("default", "my-service", nil)
		assert.NoError(t, err)

		time.Sleep(10 * time.Millisecond)

		spiffeID := "spiffe://example.org/ns/default/sa/my-service"
		cert2, err := cm.RotateCertificate(spiffeID)
		assert.NoError(t, err)
		assert.NotNil(t, cert2)
		assert.NotEqual(t, cert1.Cert.SerialNumber, cert2.Cert.SerialNumber)
	})

	t.Run("rotate non-existent certificate", func(t *testing.T) {
		ca, _ := NewCertificateAuthority(NewCAConfig())
		keyStore := keymanager.NewMemoryKeyStore()
		cm, _ := NewCertManager(&CertManagerConfig{
			TrustDomain: "example.org",
			CA:          ca,
			KeyStore:    keyStore,
		}, nil)

		cert, err := cm.RotateCertificate("spiffe://example.org/ns/default/sa/nonexistent")
		assert.Error(t, err)
		assert.Nil(t, cert)
		assert.Contains(t, err.Error(), "certificate not found")
	})
}

func TestCertManager_RemoveCertificate(t *testing.T) {
	t.Run("remove existing certificate", func(t *testing.T) {
		ca, _ := NewCertificateAuthority(NewCAConfig())
		keyStore := keymanager.NewMemoryKeyStore()
		cm, _ := NewCertManager(&CertManagerConfig{
			TrustDomain: "example.org",
			CA:          ca,
			KeyStore:    keyStore,
		}, nil)

		_, err := cm.IssueCertificate("default", "my-service", nil)
		assert.NoError(t, err)

		spiffeID := "spiffe://example.org/ns/default/sa/my-service"
		cm.RemoveCertificate(spiffeID)

		_, ok := cm.GetCertificate(spiffeID)
		assert.False(t, ok)

		exists, err := keyStore.Exists(spiffeID)
		assert.NoError(t, err)
		assert.False(t, exists)
	})
}

func TestCertManager_ListCertificates(t *testing.T) {
	t.Run("list all certificates", func(t *testing.T) {
		ca, _ := NewCertificateAuthority(NewCAConfig())
		keyStore := keymanager.NewMemoryKeyStore()
		cm, _ := NewCertManager(&CertManagerConfig{
			TrustDomain: "example.org",
			CA:          ca,
			KeyStore:    keyStore,
		}, nil)

		_, err := cm.IssueCertificate("default", "svc1", nil)
		assert.NoError(t, err)
		_, err = cm.IssueCertificate("default", "svc2", nil)
		assert.NoError(t, err)
		_, err = cm.IssueCertificate("prod", "svc1", nil)
		assert.NoError(t, err)

		certs := cm.ListCertificates()
		assert.Equal(t, 3, len(certs))
	})

	t.Run("list empty certificates", func(t *testing.T) {
		ca, _ := NewCertificateAuthority(NewCAConfig())
		keyStore := keymanager.NewMemoryKeyStore()
		cm, _ := NewCertManager(&CertManagerConfig{
			TrustDomain: "example.org",
			CA:          ca,
			KeyStore:    keyStore,
		}, nil)

		certs := cm.ListCertificates()
		assert.Equal(t, 0, len(certs))
	})
}

func TestCertManager_VerifyCertificate(t *testing.T) {
	t.Run("verify valid certificate", func(t *testing.T) {
		ca, _ := NewCertificateAuthority(NewCAConfig())
		keyStore := keymanager.NewMemoryKeyStore()
		cm, _ := NewCertManager(&CertManagerConfig{
			TrustDomain: "example.org",
			CA:          ca,
			KeyStore:    keyStore,
		}, nil)

		certInfo, err := cm.IssueCertificate("default", "my-service", nil)
		assert.NoError(t, err)

		spiffeID, err := cm.VerifyCertificate(certInfo.Cert)
		assert.NoError(t, err)
		assert.NotNil(t, spiffeID)
		assert.Equal(t, "example.org", spiffeID.TrustDomain)
	})
}

func TestCertManager_GetTrustBundle(t *testing.T) {
	t.Run("get trust bundle", func(t *testing.T) {
		ca, _ := NewCertificateAuthority(NewCAConfig())
		keyStore := keymanager.NewMemoryKeyStore()
		cm, _ := NewCertManager(&CertManagerConfig{
			TrustDomain: "example.org",
			CA:          ca,
			KeyStore:    keyStore,
		}, nil)

		bundle := cm.GetTrustBundle()
		assert.NotEmpty(t, bundle)
	})
}

func TestCertManager_Close(t *testing.T) {
	t.Run("close cert manager", func(t *testing.T) {
		ca, _ := NewCertificateAuthority(NewCAConfig())
		keyStore := keymanager.NewMemoryKeyStore()
		cm, _ := NewCertManager(&CertManagerConfig{
			TrustDomain: "example.org",
			CA:          ca,
			KeyStore:    keyStore,
		}, nil)

		err := cm.Close()
		assert.NoError(t, err)
	})
}
