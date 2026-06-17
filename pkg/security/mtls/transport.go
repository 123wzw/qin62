package mtls

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/lightmesh/lightmesh/pkg/security/spiffe"
)

type TLSTransport struct {
	config     *MTLSConfig
	tlsConfig  *tls.Config
	certInfo   *spiffe.CertificateInfo
	caBundle   []byte
	serverName string
}

func NewTLSTransport(config *MTLSConfig) (*TLSTransport, error) {
	if config == nil {
		return nil, fmt.Errorf("mtls config is nil")
	}

	tlsConfig, err := config.ToTLSConfig()
	if err != nil {
		return nil, fmt.Errorf("create tls config failed: %w", err)
	}

	return &TLSTransport{
		config:    config,
		tlsConfig: tlsConfig,
	}, nil
}

func NewTLSTransportFromCerts(certPEM, keyPEM, caCertPEM []byte, serverName string) (*TLSTransport, error) {
	tlsConfig, err := BuildTLSConfigFromCerts(certPEM, keyPEM, caCertPEM, serverName)
	if err != nil {
		return nil, err
	}

	return &TLSTransport{
		tlsConfig:  tlsConfig,
		caBundle:   caCertPEM,
		serverName: serverName,
	}, nil
}

func NewTLSTransportFromCertInfo(certInfo *spiffe.CertificateInfo, caBundle []byte, serverName string) (*TLSTransport, error) {
	if certInfo == nil {
		return nil, fmt.Errorf("certificate info is nil")
	}

	tlsConfig, err := BuildTLSConfigFromCertInfo(certInfo, caBundle)
	if err != nil {
		return nil, err
	}

	tlsConfig.ServerName = serverName

	return &TLSTransport{
		tlsConfig:  tlsConfig,
		certInfo:   certInfo,
		caBundle:   caBundle,
		serverName: serverName,
	}, nil
}

func (t *TLSTransport) TLSConfig() *tls.Config {
	return t.tlsConfig
}

func (t *TLSTransport) NewClientTransport() *http.Transport {
	return &http.Transport{
		TLSClientConfig: t.tlsConfig,
		DialContext: (&net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
}

func (t *TLSTransport) NewHTTPClient() *http.Client {
	return &http.Client{
		Transport: t.NewClientTransport(),
		Timeout:   30 * time.Second,
	}
}

func (t *TLSTransport) NewServerConfig(clientAuth tls.ClientAuthType) *tls.Config {
	serverConfig := t.tlsConfig.Clone()
	serverConfig.ClientAuth = clientAuth
	serverConfig.GetConfigForClient = func(hi *tls.ClientHelloInfo) (*tls.Config, error) {
		return serverConfig, nil
	}
	return serverConfig
}

func (t *TLSTransport) NewListener(addr string, clientAuth tls.ClientAuthType) (net.Listener, error) {
	serverConfig := t.NewServerConfig(clientAuth)

	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("create listener failed: %w", err)
	}

	return tls.NewListener(listener, serverConfig), nil
}

func (t *TLSTransport) Dial(network, addr string) (net.Conn, error) {
	dialer := &tls.Dialer{
		NetDialer: &net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
		},
		Config: t.tlsConfig,
	}
	return dialer.Dial(network, addr)
}

func (t *TLSTransport) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	dialer := &tls.Dialer{
		NetDialer: &net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
		},
		Config: t.tlsConfig,
	}
	return dialer.DialContext(ctx, network, addr)
}

func (t *TLSTransport) NewHTTPSServer(addr string, handler http.Handler, clientAuth tls.ClientAuthType) *http.Server {
	serverConfig := t.NewServerConfig(clientAuth)
	return &http.Server{
		Addr:      addr,
		Handler:   handler,
		TLSConfig: serverConfig,
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 30 * time.Second,
		IdleTimeout:  120 * time.Second,
	}
}

func (t *TLSTransport) ListenAndServeTLS(addr string, handler http.Handler, clientAuth tls.ClientAuthType) error {
	server := t.NewHTTPSServer(addr, handler, clientAuth)
	return server.ListenAndServeTLS("", "")
}

func (t *TLSTransport) UpdateCertificate(certInfo *spiffe.CertificateInfo) error {
	if certInfo == nil {
		return fmt.Errorf("certificate info is nil")
	}

	cert, err := tls.X509KeyPair(certInfo.CertPEM, certInfo.KeyPEM)
	if err != nil {
		return fmt.Errorf("create x509 key pair failed: %w", err)
	}

	t.tlsConfig.Certificates = []tls.Certificate{cert}
	t.certInfo = certInfo
	return nil
}

func (t *TLSTransport) UpdateTrustBundle(caBundle []byte) error {
	if caBundle == nil {
		return fmt.Errorf("ca bundle is nil")
	}

	caCertPool := x509.NewCertPool()
	if !caCertPool.AppendCertsFromPEM(caBundle) {
		return fmt.Errorf("append CA cert failed")
	}

	t.tlsConfig.RootCAs = caCertPool
	t.tlsConfig.ClientCAs = caCertPool
	t.caBundle = caBundle
	return nil
}

func (t *TLSTransport) CertificateInfo() *spiffe.CertificateInfo {
	return t.certInfo
}

func (t *TLSTransport) CABundle() []byte {
	return t.caBundle
}

type GRPCTransport struct {
	transport *TLSTransport
}

func NewGRPCTransport(t *TLSTransport) *GRPCTransport {
	return &GRPCTransport{
		transport: t,
	}
}
