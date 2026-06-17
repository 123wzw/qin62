package proxy

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"time"

	"github.com/lightmesh/lightmesh/pkg/common/logging"
	"github.com/lightmesh/lightmesh/pkg/common/types"
	"github.com/lightmesh/lightmesh/pkg/config"
)

type TCPProxy struct {
	listener     config.Listener
	netListener  net.Listener
	handler      HandlerFunc
	logger       *logging.Logger
	upstreamAddr string
	tlsConfig    *config.TLSConfig
	connTimeout  time.Duration
	mu           sync.Mutex
	conns        map[net.Conn]struct{}
	wg           sync.WaitGroup
}

type TCPProxyConfig struct {
	Listener     config.Listener
	Handler      HandlerFunc
	UpstreamAddr string
	TLSConfig    *config.TLSConfig
	ConnTimeout  time.Duration
}

func NewTCPProxy(cfg TCPProxyConfig) *TCPProxy {
	if cfg.ConnTimeout == 0 {
		cfg.ConnTimeout = 30 * time.Second
	}

	return &TCPProxy{
		listener:     cfg.Listener,
		handler:      cfg.Handler,
		upstreamAddr: cfg.UpstreamAddr,
		tlsConfig:    cfg.TLSConfig,
		connTimeout:  cfg.ConnTimeout,
		logger: logging.Default().WithFields(logging.Fields{
			"component": "tcp-proxy",
			"listener":  cfg.Listener.Name,
		}),
		conns: make(map[net.Conn]struct{}),
	}
}

func (p *TCPProxy) Start(ctx context.Context) error {
	addr := fmt.Sprintf("%s:%d", p.listener.Address, p.listener.Port)
	p.logger.Infof("Starting TCP proxy on %s", addr)

	var ln net.Listener
	var err error

	if p.tlsConfig != nil && p.tlsConfig.Enabled {
		tlsConf, err := p.buildTLSConfig()
		if err != nil {
			return fmt.Errorf("failed to build TLS config: %w", err)
		}
		ln, err = tls.Listen("tcp", addr, tlsConf)
	} else {
		ln, err = net.Listen("tcp", addr)
	}

	if err != nil {
		return fmt.Errorf("failed to listen on %s: %w", addr, err)
	}

	p.netListener = ln

	go func() {
		<-ctx.Done()
		p.logger.Info("Shutting down TCP proxy")
		p.close()
	}()

	for {
		conn, err := ln.Accept()
		if err != nil {
			select {
			case <-ctx.Done():
				return nil
			default:
				p.logger.Errorf("Accept error: %v", err)
				continue
			}
		}

		p.wg.Add(1)
		go p.handleConnection(ctx, conn)
	}
}

func (p *TCPProxy) handleConnection(ctx context.Context, clientConn net.Conn) {
	defer func() {
		clientConn.Close()
		p.wg.Done()
		p.removeConn(clientConn)
	}()

	p.addConn(clientConn)

	startTime := time.Now()
	sourceAddr, _, _ := net.SplitHostPort(clientConn.RemoteAddr().String())

	proxyReq := &ProxyRequest{
		Protocol:     types.ProtocolTCP,
		ListenerName: p.listener.Name,
		SourceAddr:   sourceAddr,
		DestAddr:     p.upstreamAddr,
		StartTime:    startTime,
	}

	if p.handler != nil {
		resp, err := p.handler(ctx, proxyReq)
		if err != nil {
			p.logger.WithError(err).Error("TCP proxy handler error")
			return
		}
		if resp != nil && resp.DestAddr != "" {
			p.upstreamAddr = resp.DestAddr
		}
	}

	if p.upstreamAddr == "" {
		p.logger.Error("No upstream address configured")
		return
	}

	var upstreamConn net.Conn
	var err error

	if p.tlsConfig != nil && p.tlsConfig.Enabled {
		tlsConf, err := p.buildClientTLSConfig()
		if err != nil {
			p.logger.WithError(err).Error("Failed to build client TLS config")
			return
		}
		upstreamConn, err = tls.DialWithDialer(&net.Dialer{Timeout: p.connTimeout}, "tcp", p.upstreamAddr, tlsConf)
	} else {
		upstreamConn, err = net.DialTimeout("tcp", p.upstreamAddr, p.connTimeout)
	}

	if err != nil {
		p.logger.WithError(err).Errorf("Failed to connect to upstream %s", p.upstreamAddr)
		return
	}
	defer upstreamConn.Close()

	p.logger.WithFields(logging.Fields{
		"client":   clientConn.RemoteAddr(),
		"upstream": p.upstreamAddr,
	}).Debug("Forwarding TCP connection")

	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		p.forward(clientConn, upstreamConn, "client->upstream")
	}()

	go func() {
		defer wg.Done()
		p.forward(upstreamConn, clientConn, "upstream->client")
	}()

	wg.Wait()

	duration := time.Since(startTime)
	p.logger.WithFields(logging.Fields{
		"client":     clientConn.RemoteAddr(),
		"upstream":   p.upstreamAddr,
		"duration_ms": duration.Milliseconds(),
	}).Debug("TCP connection closed")
}

func (p *TCPProxy) forward(dst, src net.Conn, direction string) {
	buf := make([]byte, 32*1024)
	for {
		n, err := src.Read(buf)
		if n > 0 {
			_, writeErr := dst.Write(buf[:n])
			if writeErr != nil {
				p.logger.WithError(writeErr).Debugf("Write error %s", direction)
				return
			}
		}
		if err != nil {
			if err != io.EOF {
				p.logger.WithError(err).Debugf("Read error %s", direction)
			}
			return
		}
	}
}

func (p *TCPProxy) buildTLSConfig() (*tls.Config, error) {
	tlsConf := &tls.Config{
		MinVersion: tls.VersionTLS12,
	}

	if p.tlsConfig.CertificateFile != "" && p.tlsConfig.PrivateKeyFile != "" {
		cert, err := tls.LoadX509KeyPair(p.tlsConfig.CertificateFile, p.tlsConfig.PrivateKeyFile)
		if err != nil {
			return nil, fmt.Errorf("failed to load server certificate: %w", err)
		}
		tlsConf.Certificates = []tls.Certificate{cert}
	}

	if p.tlsConfig.CACertificateFile != "" {
		caCert, err := os.ReadFile(p.tlsConfig.CACertificateFile)
		if err != nil {
			return nil, fmt.Errorf("failed to read CA certificate: %w", err)
		}
		caCertPool := x509.NewCertPool()
		if !caCertPool.AppendCertsFromPEM(caCert) {
			return nil, fmt.Errorf("failed to parse CA certificate")
		}
		tlsConf.ClientCAs = caCertPool
		tlsConf.ClientAuth = tls.RequireAndVerifyClientCert
	}

	return tlsConf, nil
}

func (p *TCPProxy) buildClientTLSConfig() (*tls.Config, error) {
	tlsConf := &tls.Config{
		InsecureSkipVerify: p.tlsConfig.InsecureSkipVerify,
		MinVersion:         tls.VersionTLS12,
	}

	if p.tlsConfig.CACertificateFile != "" {
		caCert, err := os.ReadFile(p.tlsConfig.CACertificateFile)
		if err != nil {
			return nil, fmt.Errorf("failed to read CA certificate: %w", err)
		}
		caCertPool := x509.NewCertPool()
		if !caCertPool.AppendCertsFromPEM(caCert) {
			return nil, fmt.Errorf("failed to parse CA certificate")
		}
		tlsConf.RootCAs = caCertPool
	}

	if p.tlsConfig.CertificateFile != "" && p.tlsConfig.PrivateKeyFile != "" {
		cert, err := tls.LoadX509KeyPair(p.tlsConfig.CertificateFile, p.tlsConfig.PrivateKeyFile)
		if err != nil {
			return nil, fmt.Errorf("failed to load client certificate: %w", err)
		}
		tlsConf.Certificates = []tls.Certificate{cert}
	}

	return tlsConf, nil
}

func (p *TCPProxy) addConn(conn net.Conn) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.conns[conn] = struct{}{}
}

func (p *TCPProxy) removeConn(conn net.Conn) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.conns, conn)
}

func (p *TCPProxy) close() {
	if p.netListener != nil {
		p.netListener.Close()
	}

	p.mu.Lock()
	for conn := range p.conns {
		conn.Close()
	}
	p.mu.Unlock()

	p.wg.Wait()
}

func (p *TCPProxy) GetListener() config.Listener {
	return p.listener
}

func (p *TCPProxy) ActiveConnections() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.conns)
}
