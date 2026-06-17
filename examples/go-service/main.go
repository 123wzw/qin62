package main

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"

	trafficcircuitbreaker "d:/标注项目/hbiaozhu/0601/qin62/pkg/traffic/circuitbreaker"
	trafficloadbalancer "d:/标注项目/hbiaozhu/0601/qin62/pkg/traffic/loadbalancer"
	trafficratelimit "d:/标注项目/hbiaozhu/0601/qin62/pkg/traffic/ratelimit"
	trafficrouter "d:/标注项目/hbiaozhu/0601/qin62/pkg/traffic/router"
	securitymtls "d:/标注项目/hbiaozhu/0601/qin62/pkg/security/mtls"
	securityspiffe "d:/标注项目/hbiaozhu/0601/qin62/pkg/security/spiffe"
	telemetrymetrics "d:/标注项目/hbiaozhu/0601/qin62/pkg/telemetry/metrics"
)

type Config struct {
	ServiceName string
	Port        int
	TrustDomain string
}

type Service struct {
	config          Config
	router          *trafficrouter.WeightedRouter
	lb              trafficloadbalancer.LoadBalancer
	cb              *trafficcircuitbreaker.CircuitBreaker
	ratelimiter     *trafficratelimit.TokenBucket
	metrics         *telemetrymetrics.PrometheusMetrics
	authorizer      *securitymtls.SPIFFEAuthorizer
	spiffeID        string
}

func NewService(cfg Config) (*Service, error) {
	spiffeID := securityspiffe.GenerateSPIFFEID(cfg.TrustDomain, "default", cfg.ServiceName)
	if !securityspiffe.IsValidSPIFFEID(spiffeID) {
		return nil, fmt.Errorf("invalid SPIFFE ID: %s", spiffeID)
	}

	endpoints := []trafficloadbalancer.Endpoint{
		{Addr: "backend-v1:8080", Weight: 80, Tags: map[string]string{"version": "v1"}},
		{Addr: "backend-v2:8080", Weight: 20, Tags: map[string]string{"version": "v2"}},
	}

	lb := trafficloadbalancer.NewWeightedRoundRobin(endpoints)

	router := trafficrouter.NewWeightedRouter()
	router.AddRoute("v1", 80, "backend-v1:8080")
	router.AddRoute("v2", 20, "backend-v2:8080")

	cb := trafficcircuitbreaker.NewCircuitBreaker("backend-service", &trafficcircuitbreaker.Config{
		ErrorThreshold:         0.5,
		RequestVolumeThreshold: 20,
		SleepWindow:            30 * time.Second,
		HalfOpenRequests:       5,
		WindowSize:             60 * time.Second,
	})

	ratelimiter := trafficratelimit.NewTokenBucket(100, 10, time.Second)

	metrics := telemetrymetrics.NewPrometheusMetrics("user_service")

	authorizer := securitymtls.NewSPIFFEAuthorizer([]string{
		fmt.Sprintf("spiffe://%s/ns/default/sa/frontend", cfg.TrustDomain),
		fmt.Sprintf("spiffe://%s/ns/default/sa/*", cfg.TrustDomain),
	})

	return &Service{
		config:      cfg,
		router:      router,
		lb:          lb,
		cb:          cb,
		ratelimiter: ratelimiter,
		metrics:     metrics,
		authorizer:  authorizer,
		spiffeID:    spiffeID,
	}, nil
}

func (s *Service) handleAPI(w http.ResponseWriter, r *http.Request) {
	start := time.Now()

	if !s.ratelimiter.Allow() {
		s.metrics.IncRateLimitRejected(r.URL.Path)
		http.Error(w, `{"error":"rate limit exceeded"}`, http.StatusTooManyRequests)
		return
	}

	if err := s.authorizer.Authorize(r.Context(), r); err != nil {
		s.metrics.IncCircuitBreakerRejected(r.URL.Path, "auth")
		http.Error(w, `{"error":"unauthorized"}`, http.StatusForbidden)
		return
	}

	if err := s.cb.Allow(); err != nil {
		s.metrics.IncCircuitBreakerRejected(r.URL.Path, "circuit_open")
		http.Error(w, `{"error":"service unavailable"}`, http.StatusServiceUnavailable)
		return
	}

	endpoint, err := s.lb.Next()
	if err != nil {
		s.cb.OnError(err)
		http.Error(w, `{"error":"no backend available"}`, http.StatusServiceUnavailable)
		return
	}

	target, err := s.router.Route(map[string]string{
		"X-User-Group": r.Header.Get("X-User-Group"),
	})
	if err != nil {
		target = endpoint.Addr
	}

	s.metrics.IncRequestTotal(r.URL.Path, r.Method)
	s.metrics.SetActiveConnections(r.URL.Path, 1)

	w.Header().Set("X-SPIFFE-ID", s.spiffeID)
	w.Header().Set("X-Backend", target)
	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, `{"status":"ok","service":"%s","version":"v1"}`, s.config.ServiceName)

	duration := time.Since(start)
	s.metrics.ObserveRequestDuration(r.URL.Path, r.Method, duration)
	s.metrics.OnSuccess(duration)
	s.cb.OnSuccess(duration)
	s.metrics.SetActiveConnections(r.URL.Path, -1)
}

func (s *Service) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, `{"status":"healthy"}`)
}

func (s *Service) handleConfig(w http.ResponseWriter, r *http.Request) {
	cbState := s.cb.State()
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, `{
		"service": "%s",
		"spiffe_id": "%s",
		"circuit_breaker": {
			"state": "%s",
			"error_threshold": 0.5,
			"sleep_window": "30s"
		},
		"rate_limit": {
			"bucket_size": 100,
			"refill_rate": 10
		},
		"routing": {
			"v1_weight": 80,
			"v2_weight": 20
		}
	}`, s.config.ServiceName, s.spiffeID, cbState)
}

func (s *Service) handleTrafficShift(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		V1Weight int `json:"v1_weight"`
		V2Weight int `json:"v2_weight"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, `{"error":"invalid request body"}`, http.StatusBadRequest)
		return
	}

	if req.V1Weight+req.V2Weight != 100 {
		http.Error(w, `{"error":"weights must sum to 100"}`, http.StatusBadRequest)
		return
	}

	s.router.UpdateRoute("v1", req.V1Weight)
	s.router.UpdateRoute("v2", req.V2Weight)

	newEndpoints := []trafficloadbalancer.Endpoint{
		{Addr: "backend-v1:8080", Weight: req.V1Weight, Tags: map[string]string{"version": "v1"}},
		{Addr: "backend-v2:8080", Weight: req.V2Weight, Tags: map[string]string{"version": "v2"}},
	}
	s.lb.UpdateEndpoints(newEndpoints)

	log.Printf("Traffic shifted: v1=%d%%, v2=%d%%", req.V1Weight, req.V2Weight)

	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, `{"status":"ok","v1_weight":%d,"v2_weight":%d}`, req.V1Weight, req.V2Weight)
}

func (s *Service) Run(ctx context.Context) error {
	mux := http.NewServeMux()

	authMiddleware := securitymtls.HTTPAuthMiddleware(func(ctx context.Context, cert *x509.Certificate) error {
		if len(cert.URIs) == 0 {
			return fmt.Errorf("no SPIFFE ID in certificate")
		}
		spiffeID := cert.URIs[0].String()
		if !securityspiffe.IsValidSPIFFEID(spiffeID) {
			return fmt.Errorf("invalid SPIFFE ID: %s", spiffeID)
		}
		return nil
	})

	mux.Handle("/health", http.HandlerFunc(s.handleHealth))
	mux.Handle("/metrics", promhttp.Handler())
	mux.Handle("/api/v1/users", authMiddleware(http.HandlerFunc(s.handleAPI)))
	mux.Handle("/api/v1/config", http.HandlerFunc(s.handleConfig))
	mux.Handle("/api/v1/traffic-shift", http.HandlerFunc(s.handleTrafficShift))

	server := &http.Server{
		Addr:         fmt.Sprintf(":%d", s.config.Port),
		Handler:      mux,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	errChan := make(chan error, 1)
	go func() {
		log.Printf("Starting %s service on port %d", s.config.ServiceName, s.config.Port)
		log.Printf("SPIFFE ID: %s", s.spiffeID)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errChan <- err
		}
	}()

	select {
	case <-ctx.Done():
		log.Println("Shutting down gracefully...")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		return server.Shutdown(shutdownCtx)
	case err := <-errChan:
		return err
	}
}

func main() {
	cfg := Config{
		ServiceName: getEnv("SERVICE_NAME", "user-service"),
		Port:        getEnvInt("PORT", 8080),
		TrustDomain: getEnv("TRUST_DOMAIN", "example.com"),
	}

	service, err := NewService(cfg)
	if err != nil {
		log.Fatalf("Failed to create service: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		<-sigChan
		log.Println("Received shutdown signal")
		cancel()
	}()

	if err := service.Run(ctx); err != nil {
		log.Fatalf("Service failed: %v", err)
	}

	log.Println("Service stopped gracefully")
}

func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

func getEnvInt(key string, defaultValue int) int {
	if value := os.Getenv(key); value != "" {
		if intValue, err := strconv.Atoi(value); err == nil {
			return intValue
		}
	}
	return defaultValue
}
