package proxy

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"time"

	"github.com/lightmesh/lightmesh/pkg/common/logging"
	"github.com/lightmesh/lightmesh/pkg/common/types"
	"github.com/lightmesh/lightmesh/pkg/config"
)

type HTTPProxy struct {
	listener     config.Listener
	server       *http.Server
	reverseProxy *httputil.ReverseProxy
	handler      HandlerFunc
	logger       *logging.Logger
	upstreamAddr string
	tlsConfig    *config.TLSConfig
}

type HTTPProxyConfig struct {
	Listener     config.Listener
	Handler      HandlerFunc
	UpstreamAddr string
	TLSConfig    *config.TLSConfig
	ReadTimeout  time.Duration
	WriteTimeout time.Duration
	IdleTimeout  time.Duration
}

func NewHTTPProxy(cfg HTTPProxyConfig) *HTTPProxy {
	if cfg.ReadTimeout == 0 {
		cfg.ReadTimeout = 30 * time.Second
	}
	if cfg.WriteTimeout == 0 {
		cfg.WriteTimeout = 30 * time.Second
	}
	if cfg.IdleTimeout == 0 {
		cfg.IdleTimeout = 60 * time.Second
	}

	proxy := &HTTPProxy{
		listener:     cfg.Listener,
		handler:      cfg.Handler,
		upstreamAddr: cfg.UpstreamAddr,
		tlsConfig:    cfg.TLSConfig,
		logger:       logging.Default().WithFields(logging.Fields{
			"component": "http-proxy",
			"listener":  cfg.Listener.Name,
		}),
	}

	proxy.reverseProxy = &httputil.ReverseProxy{
		Director: proxy.director,
		Transport: &http.Transport{
			Proxy: http.ProxyFromEnvironment,
			DialContext: (&net.Dialer{
				Timeout:   30 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			MaxIdleConns:          100,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout: 10 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
		},
		ErrorHandler: proxy.errorHandler,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", proxy.handleRequest)

	proxy.server = &http.Server{
		Addr:         fmt.Sprintf("%s:%d", cfg.Listener.Address, cfg.Listener.Port),
		Handler:      mux,
		ReadTimeout:  cfg.ReadTimeout,
		WriteTimeout: cfg.WriteTimeout,
		IdleTimeout:  cfg.IdleTimeout,
	}

	return proxy
}

func (p *HTTPProxy) Start(ctx context.Context) error {
	p.logger.Infof("Starting HTTP proxy on %s", p.server.Addr)

	go func() {
		<-ctx.Done()
		p.logger.Info("Shutting down HTTP proxy")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := p.server.Shutdown(shutdownCtx); err != nil {
			p.logger.Errorf("HTTP proxy shutdown error: %v", err)
		}
	}()

	var err error
	if p.tlsConfig != nil && p.tlsConfig.Enabled {
		err = p.server.ListenAndServeTLS(p.tlsConfig.CertificateFile, p.tlsConfig.PrivateKeyFile)
	} else {
		err = p.server.ListenAndServe()
	}

	if err != nil && err != http.ErrServerClosed {
		return fmt.Errorf("HTTP proxy error: %w", err)
	}

	return nil
}

func (p *HTTPProxy) handleRequest(w http.ResponseWriter, r *http.Request) {
	startTime := time.Now()
	sourceAddr, _, _ := net.SplitHostPort(r.RemoteAddr)

	proxyReq := &ProxyRequest{
		Protocol:     types.ProtocolHTTP,
		ListenerName: p.listener.Name,
		HTTPRequest:  r,
		SourceAddr:   sourceAddr,
		DestAddr:     p.upstreamAddr,
		StartTime:    startTime,
	}

	if p.handler != nil {
		resp, err := p.handler(r.Context(), proxyReq)
		if err != nil {
			p.errorHandler(w, r, err)
			return
		}
		if resp != nil && resp.DestAddr != "" {
			p.upstreamAddr = resp.DestAddr
		}
	}

	p.reverseProxy.ServeHTTP(w, r)
}

func (p *HTTPProxy) director(r *http.Request) {
	if p.upstreamAddr != "" {
		r.URL.Scheme = "http"
		r.URL.Host = p.upstreamAddr
	}

	if _, ok := r.Header["User-Agent"]; !ok {
		r.Header.Set("User-Agent", "")
	}

	r.Header.Set("X-Forwarded-For", r.RemoteAddr)
	r.Header.Set("X-Forwarded-Proto", "http")
	r.Header.Set("X-Proxy-By", "lightmesh-dataplane")
}

func (p *HTTPProxy) errorHandler(w http.ResponseWriter, r *http.Request, err error) {
	p.logger.WithError(err).WithFields(logging.Fields{
		"method": r.Method,
		"path":   r.URL.Path,
		"remote": r.RemoteAddr,
	}).Error("HTTP proxy error")

	w.WriteHeader(http.StatusBadGateway)
	_, _ = w.Write([]byte(fmt.Sprintf("Proxy error: %v", err)))
}

func (p *HTTPProxy) GetListener() config.Listener {
	return p.listener
}

type HTTPHandler struct {
	proxy *HTTPProxy
}

func NewHTTPHandler(proxy *HTTPProxy) http.Handler {
	return &HTTPHandler{proxy: proxy}
}

func (h *HTTPHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.proxy.handleRequest(w, r)
}

func (p *HTTPProxy) Forward(ctx context.Context, r *http.Request, targetAddr string) (*http.Response, error) {
	client := &http.Client{
		Timeout: 30 * time.Second,
	}

	r.URL.Scheme = "http"
	r.URL.Host = targetAddr
	r.RequestURI = ""

	return client.Do(r)
}

func (p *HTTPProxy) CopyResponse(dst http.ResponseWriter, src *http.Response) error {
	defer src.Body.Close()

	for k, vv := range src.Header {
		for _, v := range vv {
			dst.Header().Add(k, v)
		}
	}
	dst.WriteHeader(src.StatusCode)

	_, err := io.Copy(dst, src.Body)
	return err
}
