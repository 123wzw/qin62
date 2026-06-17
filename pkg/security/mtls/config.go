package mtls

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"os"

	"github.com/lightmesh/lightmesh/pkg/security/spiffe"
)

type MTLSConfig struct {
	Enabled          bool
	CertFile         string
	KeyFile          string
	CACertFile       string
	ServerName       string
	InsecureSkipVerify bool
	ClientAuth       tls.ClientAuthType
	MinVersion       uint16
	MaxVersion       uint16
	CipherSuites     []uint16
	CurvePreferences []tls.CurveID
}

type MTLSConfigBuilder struct {
	config *MTLSConfig
}

func NewMTLSConfig() *MTLSConfig {
	return &MTLSConfig{
		Enabled:    true,
		ClientAuth: tls.RequireAndVerifyClientCert,
		MinVersion: tls.VersionTLS12,
		CurvePreferences: []tls.CurveID{
			tls.CurveP256,
			tls.X25519,
		},
	}
}

func NewMTLSConfigBuilder() *MTLSConfigBuilder {
	return &MTLSConfigBuilder{
		config: NewMTLSConfig(),
	}
}

func (b *MTLSConfigBuilder) WithCertFile(certFile string) *MTLSConfigBuilder {
	b.config.CertFile = certFile
	return b
}

func (b *MTLSConfigBuilder) WithKeyFile(keyFile string) *MTLSConfigBuilder {
	b.config.KeyFile = keyFile
	return b
}

func (b *MTLSConfigBuilder) WithCACertFile(caCertFile string) *MTLSConfigBuilder {
	b.config.CACertFile = caCertFile
	return b
}

func (b *MTLSConfigBuilder) WithServerName(serverName string) *MTLSConfigBuilder {
	b.config.ServerName = serverName
	return b
}

func (b *MTLSConfigBuilder) WithClientAuth(clientAuth tls.ClientAuthType) *MTLSConfigBuilder {
	b.config.ClientAuth = clientAuth
	return b
}

func (b *MTLSConfigBuilder) WithInsecureSkipVerify(insecure bool) *MTLSConfigBuilder {
	b.config.InsecureSkipVerify = insecure
	return b
}

func (b *MTLSConfigBuilder) WithMinVersion(version uint16) *MTLSConfigBuilder {
	b.config.MinVersion = version
	return b
}

func (b *MTLSConfigBuilder) Build() *MTLSConfig {
	return b.config
}

func (c *MTLSConfig) ToTLSConfig() (*tls.Config, error) {
	if !c.Enabled {
		return nil, nil
	}

	tlsConfig := &tls.Config{
		MinVersion:       c.MinVersion,
		MaxVersion:       c.MaxVersion,
		CipherSuites:     c.CipherSuites,
		CurvePreferences: c.CurvePreferences,
		InsecureSkipVerify: c.InsecureSkipVerify,
		ServerName:       c.ServerName,
		ClientAuth:       c.ClientAuth,
	}

	if c.CACertFile != "" {
		caCert, err := os.ReadFile(c.CACertFile)
		if err != nil {
			return nil, fmt.Errorf("read CA cert failed: %w", err)
		}
		caCertPool := x509.NewCertPool()
		if !caCertPool.AppendCertsFromPEM(caCert) {
			return nil, fmt.Errorf("append CA cert failed")
		}
		tlsConfig.RootCAs = caCertPool
		tlsConfig.ClientCAs = caCertPool
	}

	if c.CertFile != "" && c.KeyFile != "" {
		cert, err := tls.LoadX509KeyPair(c.CertFile, c.KeyFile)
		if err != nil {
			return nil, fmt.Errorf("load x509 key pair failed: %w", err)
		}
		tlsConfig.Certificates = []tls.Certificate{cert}
	}

	return tlsConfig, nil
}

func BuildTLSConfigFromCerts(certPEM, keyPEM, caCertPEM []byte, serverName string) (*tls.Config, error) {
	tlsConfig := &tls.Config{
		MinVersion: tls.VersionTLS12,
		ClientAuth: tls.RequireAndVerifyClientCert,
		CurvePreferences: []tls.CurveID{
			tls.CurveP256,
			tls.X25519,
		},
		ServerName: serverName,
	}

	if caCertPEM != nil {
		caCertPool := x509.NewCertPool()
		if !caCertPool.AppendCertsFromPEM(caCertPEM) {
			return nil, fmt.Errorf("append CA cert failed")
		}
		tlsConfig.RootCAs = caCertPool
		tlsConfig.ClientCAs = caCertPool
	}

	if certPEM != nil && keyPEM != nil {
		cert, err := tls.X509KeyPair(certPEM, keyPEM)
		if err != nil {
			return nil, fmt.Errorf("create x509 key pair failed: %w", err)
		}
		tlsConfig.Certificates = []tls.Certificate{cert}
	}

	return tlsConfig, nil
}

func BuildTLSConfigFromCertInfo(certInfo *spiffe.CertificateInfo, caBundle []byte) (*tls.Config, error) {
	if certInfo == nil {
		return nil, fmt.Errorf("certificate info is nil")
	}

	return BuildTLSConfigFromCerts(
		certInfo.CertPEM,
		certInfo.KeyPEM,
		caBundle,
		"",
	)
}

func BuildServerTLSConfig(certInfo *spiffe.CertificateInfo, caBundle []byte, clientAuth tls.ClientAuthType) (*tls.Config, error) {
	tlsConfig, err := BuildTLSConfigFromCertInfo(certInfo, caBundle)
	if err != nil {
		return nil, err
	}
	tlsConfig.ClientAuth = clientAuth
	return tlsConfig, nil
}

func BuildClientTLSConfig(certInfo *spiffe.CertificateInfo, caBundle []byte, serverName string) (*tls.Config, error) {
	tlsConfig, err := BuildTLSConfigFromCertInfo(certInfo, caBundle)
	if err != nil {
		return nil, err
	}
	tlsConfig.ServerName = serverName
	return tlsConfig, nil
}

func GetRecommendedCipherSuites() []uint16 {
	return []uint16{
		tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
		tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
		tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305,
		tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305,
		tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
		tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
	}
}
