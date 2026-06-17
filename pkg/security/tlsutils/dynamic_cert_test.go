package tlsutils

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func generateTestCert(t *testing.T, commonName string, validFor time.Duration) (certPEM, keyPEM []byte) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	serialNumberLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serialNumber, err := rand.Int(rand.Reader, serialNumberLimit)
	require.NoError(t, err)

	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: serialNumber,
		Subject: pkix.Name{
			Organization: []string{"LightMesh Test"},
			CommonName:   commonName,
		},
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              now.Add(validFor),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		DNSNames:              []string{"localhost", "127.0.0.1"},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
	}

	derBytes, err := x509.CreateCertificate(rand.Reader, template, template, &priv.PublicKey, priv)
	require.NoError(t, err)

	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: derBytes})
	keyBytes, err := x509.MarshalECPrivateKey(priv)
	require.NoError(t, err)
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyBytes})
	return
}

func writeTempFile(t *testing.T, data []byte, pattern string) string {
	f, err := os.CreateTemp("", pattern)
	require.NoError(t, err)
	_, err = f.Write(data)
	require.NoError(t, err)
	require.NoError(t, f.Close())
	t.Cleanup(func() { os.Remove(f.Name()) })
	return f.Name()
}

func TestDynamicCertificate_Load(t *testing.T) {
	t.Run("初始加载证书", func(t *testing.T) {
		certPEM, keyPEM := generateTestCert(t, "test.example.com", 24*time.Hour)
		certFile := writeTempFile(t, certPEM, "cert-*.pem")
		keyFile := writeTempFile(t, keyPEM, "key-*.pem")

		dc, err := NewDynamicCertificate(DynamicCertificateConfig{
			CertFile: certFile,
			KeyFile:  keyFile,
		})
		require.NoError(t, err)
		require.NotNil(t, dc)

		cert, err := dc.GetCertificate(nil)
		require.NoError(t, err)
		require.NotNil(t, cert)

		x509Cert, err := x509.ParseCertificate(cert.Certificate[0])
		require.NoError(t, err)
		assert.Equal(t, "test.example.com", x509Cert.Subject.CommonName)
	})

	t.Run("证书热轮换 - 重新加载后获取新证书", func(t *testing.T) {
		certPEMv1, keyPEMv1 := generateTestCert(t, "v1.example.com", 1*time.Hour)
		certFile := writeTempFile(t, certPEMv1, "cert-*.pem")
		keyFile := writeTempFile(t, keyPEMv1, "key-*.pem")

		dc, err := NewDynamicCertificate(DynamicCertificateConfig{
			CertFile: certFile,
			KeyFile:  keyFile,
		})
		require.NoError(t, err)

		var rotated int32
		dc.AddWatcher(func(cert *tls.Certificate, caPool *x509.CertPool) {
			atomic.AddInt32(&rotated, 1)
		})

		certPEMv2, keyPEMv2 := generateTestCert(t, "v2.example.com", 24*time.Hour)
		require.NoError(t, os.WriteFile(certFile, certPEMv2, 0600))
		require.NoError(t, os.WriteFile(keyFile, keyPEMv2, 0600))

		require.NoError(t, dc.Reload())

		cert, err := dc.GetCertificate(nil)
		require.NoError(t, err)
		x509Cert, err := x509.ParseCertificate(cert.Certificate[0])
		require.NoError(t, err)
		assert.Equal(t, "v2.example.com", x509Cert.Subject.CommonName)

		time.Sleep(50 * time.Millisecond)
		assert.Equal(t, int32(1), atomic.LoadInt32(&rotated), "应该触发Watcher回调")
	})

	t.Run("CA证书热加载", func(t *testing.T) {
		caPEM, _ := generateTestCert(t, "Root CA", 365*24*time.Hour)
		certPEM, keyPEM := generateTestCert(t, "server", 24*time.Hour)

		caFile := writeTempFile(t, caPEM, "ca-*.pem")
		certFile := writeTempFile(t, certPEM, "cert-*.pem")
		keyFile := writeTempFile(t, keyPEM, "key-*.pem")

		dc, err := NewDynamicCertificate(DynamicCertificateConfig{
			CertFile: certFile,
			KeyFile:  keyFile,
			CAFile:   caFile,
		})
		require.NoError(t, err)

		caPool := dc.GetRootCAs()
		require.NotNil(t, caPool)

		subjects := caPool.Subjects()
		assert.Len(t, subjects, 1, "CA池应该包含1个CA证书")
	})

	t.Run("客户端证书获取 - GetClientCertificate", func(t *testing.T) {
		certPEM, keyPEM := generateTestCert(t, "client", 24*time.Hour)
		certFile := writeTempFile(t, certPEM, "cert-*.pem")
		keyFile := writeTempFile(t, keyPEM, "key-*.pem")

		dc, err := NewDynamicCertificate(DynamicCertificateConfig{
			CertFile: certFile,
			KeyFile:  keyFile,
		})
		require.NoError(t, err)

		clientCert, err := dc.GetClientCertificate(nil)
		require.NoError(t, err)
		require.NotNil(t, clientCert)
	})

	t.Run("生成TLS配置 - ClientTLSConfig/ServerTLSConfig", func(t *testing.T) {
		certPEM, keyPEM := generateTestCert(t, "server", 24*time.Hour)
		certFile := writeTempFile(t, certPEM, "cert-*.pem")
		keyFile := writeTempFile(t, keyPEM, "key-*.pem")

		dc, err := NewDynamicCertificate(DynamicCertificateConfig{
			CertFile: certFile,
			KeyFile:  keyFile,
		})
		require.NoError(t, err)

		clientTLS := dc.ClientTLSConfig()
		require.NotNil(t, clientTLS)
		require.NotNil(t, clientTLS.GetClientCertificate)
		assert.Equal(t, uint16(tls.VersionTLS12), clientTLS.MinVersion)

		serverTLS := dc.ServerTLSConfig()
		require.NotNil(t, serverTLS)
		require.NotNil(t, serverTLS.GetCertificate)
	})

	t.Run("证书过期信息", func(t *testing.T) {
		certPEM, keyPEM := generateTestCert(t, "expiring-soon", 100*time.Millisecond)
		certFile := writeTempFile(t, certPEM, "cert-*.pem")
		keyFile := writeTempFile(t, keyPEM, "key-*.pem")

		dc, err := NewDynamicCertificate(DynamicCertificateConfig{
			CertFile: certFile,
			KeyFile:  keyFile,
		})
		require.NoError(t, err)

		_, expiresAt := dc.GetCertificateInfo()
		assert.False(t, expiresAt.IsZero())

		time.Sleep(200 * time.Millisecond)

		var reloaded int32
		dc.AddWatcher(func(cert *tls.Certificate, caPool *x509.CertPool) {
			atomic.AddInt32(&reloaded, 1)
		})

		_, err = dc.GetCertificate(nil)
		require.NoError(t, err)

		newCertPEM, newKeyPEM := generateTestCert(t, "renewed", 24*time.Hour)
		require.NoError(t, os.WriteFile(certFile, newCertPEM, 0600))
		require.NoError(t, os.WriteFile(keyFile, newKeyPEM, 0600))

		time.Sleep(50 * time.Millisecond)
	})
}

func TestDynamicCertificate_MultipleWatchers(t *testing.T) {
	t.Run("多个Watcher都被通知", func(t *testing.T) {
		certPEM, keyPEM := generateTestCert(t, "test", 24*time.Hour)
		certFile := writeTempFile(t, certPEM, "cert-*.pem")
		keyFile := writeTempFile(t, keyPEM, "key-*.pem")

		dc, err := NewDynamicCertificate(DynamicCertificateConfig{
			CertFile: certFile,
			KeyFile:  keyFile,
		})
		require.NoError(t, err)

		var count1, count2 int32
		dc.AddWatcher(func(cert *tls.Certificate, caPool *x509.CertPool) {
			atomic.AddInt32(&count1, 1)
		})
		dc.AddWatcher(func(cert *tls.Certificate, caPool *x509.CertPool) {
			atomic.AddInt32(&count2, 1)
		})

		newCertPEM, newKeyPEM := generateTestCert(t, "rotated", 24*time.Hour)
		require.NoError(t, os.WriteFile(certFile, newCertPEM, 0600))
		require.NoError(t, os.WriteFile(keyFile, newKeyPEM, 0600))
		require.NoError(t, dc.Reload())

		time.Sleep(50 * time.Millisecond)

		assert.Equal(t, int32(1), atomic.LoadInt32(&count1), "Watcher 1应该被通知")
		assert.Equal(t, int32(1), atomic.LoadInt32(&count2), "Watcher 2应该被通知")
	})
}
