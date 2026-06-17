package dashboard

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/mux"
	"github.com/lightmesh/lightmesh/pkg/common/logging"
	"github.com/lightmesh/lightmesh/pkg/dashboard/api"
	"github.com/sirupsen/logrus"
)

type ServerConfig struct {
	Address         string
	Port            int
	Registry        api.ServiceRegistry
	MetricsProvider api.MetricsProvider
	LogProvider     api.LogProvider
}

type Server struct {
	mu              sync.RWMutex
	cfg             *ServerConfig
	logger          *logrus.Logger
	router          *mux.Router
	httpServer      *http.Server
	topologyAPI     *api.TopologyAPI
	servicesAPI     *api.ServicesAPI
	logsAPI         *api.LogsAPI
	wsHub           *WebSocketHub
}

func NewServer(cfg *ServerConfig) *Server {
	logger := logging.NewLogger(&logging.Config{
		Level:  "info",
		Format: "json",
	})

	s := &Server{
		cfg:    cfg,
		logger: logger,
		wsHub:  newWebSocketHub(logger),
	}

	return s
}

func (s *Server) Start() error {
	s.logger.Infof("Starting dashboard server on %s:%d", s.cfg.Address, s.cfg.Port)

	s.initAPIs()
	s.initRouter()
	s.initHTTPServer()

	go s.wsHub.run()

	go func() {
		if err := s.httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			s.logger.WithError(err).Error("Dashboard server failed")
		}
	}()

	s.logger.Info("Dashboard server started successfully")
	return nil
}

func (s *Server) Stop() error {
	s.logger.Info("Stopping dashboard server")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if s.httpServer != nil {
		if err := s.httpServer.Shutdown(ctx); err != nil {
			s.logger.WithError(err).Warn("Dashboard server shutdown error")
		}
	}

	s.wsHub.stop()

	s.logger.Info("Dashboard server stopped")
	return nil
}

func (s *Server) initAPIs() {
	s.topologyAPI = api.NewTopologyAPI(&api.TopologyAPIConfig{
		Registry:        s.cfg.Registry,
		MetricsProvider: s.cfg.MetricsProvider,
		Logger:          s.logger,
	})

	s.servicesAPI = api.NewServicesAPI(&api.ServicesAPIConfig{
		Registry:        s.cfg.Registry,
		MetricsProvider: s.cfg.MetricsProvider,
		Logger:          s.logger,
	})

	s.logsAPI = api.NewLogsAPI(&api.LogsAPIConfig{
		LogProvider: s.cfg.LogProvider,
		Logger:      s.logger,
	})
}

func (s *Server) initRouter() {
	s.router = mux.NewRouter()

	s.router.Use(s.corsMiddleware)
	s.router.Use(s.loggingMiddleware)

	apiRouter := s.router.PathPrefix("/api").Subrouter()

	apiRouter.HandleFunc("/topology", s.topologyAPI.GetTopology).Methods("GET")
	apiRouter.HandleFunc("/topology/{service}", s.topologyAPI.GetServiceTopology).Methods("GET")
	apiRouter.HandleFunc("/topology/rca", s.topologyAPI.RunRCA).Methods("GET")
	apiRouter.HandleFunc("/topology/ws", s.handleTopologyWebSocket)

	apiRouter.HandleFunc("/services", s.servicesAPI.ListServices).Methods("GET")
	apiRouter.HandleFunc("/services/{name}", s.servicesAPI.GetService).Methods("GET")
	apiRouter.HandleFunc("/services/{name}/metrics", s.servicesAPI.GetServiceMetrics).Methods("GET")

	apiRouter.HandleFunc("/logs", s.logsAPI.GetLogs).Methods("GET")
	apiRouter.HandleFunc("/logs/ws", s.handleLogWebSocket)

	s.router.PathPrefix("/").Handler(http.FileServer(http.FS(GetStaticFS()))).Methods("GET")
}

func (s *Server) initHTTPServer() {
	addr := fmt.Sprintf("%s:%d", s.cfg.Address, s.cfg.Port)
	s.httpServer = &http.Server{
		Addr:         addr,
		Handler:      s.router,
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 30 * time.Second,
		IdleTimeout:  60 * time.Second,
	}
}

func (s *Server) corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")

		if r.Method == "OPTIONS" {
			w.WriteHeader(http.StatusOK)
			return
		}

		next.ServeHTTP(w, r)
	})
}

func (s *Server) loggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()

		s.logger.WithFields(logrus.Fields{
			"method": r.Method,
			"path":   r.URL.Path,
			"remote": r.RemoteAddr,
		}).Debug("Dashboard API request")

		next.ServeHTTP(w, r)

		s.logger.WithFields(logrus.Fields{
			"method":   r.Method,
			"path":     r.URL.Path,
			"duration": time.Since(start),
		}).Debug("Dashboard API response")
	})
}

func (s *Server) handleTopologyWebSocket(w http.ResponseWriter, r *http.Request) {
	s.wsHub.handleWebSocket(w, r, "topology")
}

func (s *Server) handleLogWebSocket(w http.ResponseWriter, r *http.Request) {
	s.wsHub.handleWebSocket(w, r, "logs")
}

func (s *Server) BroadcastTopologyUpdate(data interface{}) {
	s.wsHub.broadcast("topology", data)
}

func (s *Server) BroadcastLog(data interface{}) {
	s.wsHub.broadcast("logs", data)
}

type WebSocketHub struct {
	mu          sync.RWMutex
	logger      *logrus.Logger
	clients     map[string]map[*WebSocketClient]bool
	broadcastCh chan *WebSocketMessage
	stopCh      chan struct{}
}

type WebSocketMessage struct {
	Type string
	Data interface{}
}

type WebSocketClient struct {
	conn   interface{}
	send   chan []byte
	topics map[string]bool
}

func newWebSocketHub(logger *logrus.Logger) *WebSocketHub {
	return &WebSocketHub{
		logger:      logger,
		clients:     make(map[string]map[*WebSocketClient]bool),
		broadcastCh: make(chan *WebSocketMessage, 100),
		stopCh:      make(chan struct{}),
	}
}

func (h *WebSocketHub) run() {
	for {
		select {
		case msg := <-h.broadcastCh:
			h.dispatchMessage(msg)
		case <-h.stopCh:
			return
		}
	}
}

func (h *WebSocketHub) stop() {
	close(h.stopCh)
}

func (h *WebSocketHub) dispatchMessage(msg *WebSocketMessage) {
	h.mu.RLock()
	defer h.mu.RUnlock()

	if clients, ok := h.clients[msg.Type]; ok {
		for client := range clients {
			select {
			case client.send <- []byte(fmt.Sprintf("%v", msg.Data)):
			default:
			}
		}
	}
}

func (h *WebSocketHub) broadcast(msgType string, data interface{}) {
	select {
	case h.broadcastCh <- &WebSocketMessage{
		Type: msgType,
		Data: data,
	}:
	case <-h.stopCh:
	}
}

func (h *WebSocketHub) handleWebSocket(w http.ResponseWriter, r *http.Request, msgType string) {
	upgrader := &struct{}{}
	_ = upgrader

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusNotImplemented)
	fmt.Fprintf(w, `{"error":"WebSocket not implemented yet, use polling instead"}`)
}
