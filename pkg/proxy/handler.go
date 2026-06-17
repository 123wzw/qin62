package proxy

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/lightmesh/lightmesh/pkg/common/logging"
	"github.com/lightmesh/lightmesh/pkg/common/types"
	"github.com/lightmesh/lightmesh/pkg/traffic"
	"github.com/lightmesh/lightmesh/pkg/traffic/loadbalancer"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

var (
	requestsTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "proxy_requests_total",
		Help: "Total number of proxy requests",
	}, []string{"protocol", "listener", "status"})

	requestDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "proxy_request_duration_seconds",
		Help:    "Proxy request duration in seconds",
		Buckets: prometheus.DefBuckets,
	}, []string{"protocol", "listener"})

	activeConnections = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "proxy_active_connections",
		Help: "Number of active connections",
	}, []string{"protocol", "listener"})
)

type HandlerFunc func(ctx context.Context, req *ProxyRequest) (*ProxyResponse, error)

type Middleware func(next HandlerFunc) HandlerFunc

type ProxyRequest struct {
	Protocol     types.Protocol
	ListenerName string
	HTTPRequest  *http.Request
	SourceAddr   string
	DestAddr     string
	Context      context.Context
	StartTime    time.Time
	TraceID      string
	SpanID       string
}

type ProxyResponse struct {
	StatusCode   int
	Headers      http.Header
	Body         []byte
	TargetAddr   string
	Duration     time.Duration
	TrafficStats *TrafficStats
}

type TrafficStats struct {
	LoadBalancerUsed string
	RouteTarget      string
	CircuitBreaker   string
	RateLimit        string
}

type HandlerChain struct {
	middlewares []Middleware
	logger      *logging.Logger
}

func NewHandlerChain() *HandlerChain {
	return &HandlerChain{
		middlewares: make([]Middleware, 0),
		logger:      logging.Default().WithField("component", "handler-chain"),
	}
}

func (h *HandlerChain) Use(middlewares ...Middleware) {
	h.middlewares = append(h.middlewares, middlewares...)
}

func (h *HandlerChain) Then(handler HandlerFunc) HandlerFunc {
	for i := len(h.middlewares) - 1; i >= 0; i-- {
		handler = h.middlewares[i](handler)
	}
	return handler
}

func TracingMiddleware(tracerName string) Middleware {
	tracer := otel.Tracer(tracerName)
	return func(next HandlerFunc) HandlerFunc {
		return func(ctx context.Context, req *ProxyRequest) (*ProxyResponse, error) {
			spanCtx := ctx
			if req.HTTPRequest != nil {
				spanCtx = req.HTTPRequest.Context()
			}

			ctx, span := tracer.Start(spanCtx, "proxy.request",
				trace.WithAttributes(
					attribute.String("protocol", string(req.Protocol)),
					attribute.String("listener", req.ListenerName),
					attribute.String("source_addr", req.SourceAddr),
				),
			)
			defer span.End()

			req.Context = ctx
			req.TraceID = span.SpanContext().TraceID().String()
			req.SpanID = span.SpanContext().SpanID().String()

			resp, err := next(ctx, req)
			if err != nil {
				span.RecordError(err)
				span.SetStatus(codes.Error, err.Error())
				return nil, err
			}

			if resp != nil {
				span.SetAttributes(
					attribute.Int("status_code", resp.StatusCode),
					attribute.String("target_addr", resp.TargetAddr),
					attribute.Float64("duration_ms", float64(resp.Duration.Milliseconds())),
				)
			}

			span.SetStatus(codes.Ok, "")
			return resp, nil
		}
	}
}

func MetricsMiddleware() Middleware {
	return func(next HandlerFunc) HandlerFunc {
		return func(ctx context.Context, req *ProxyRequest) (*ProxyResponse, error) {
			startTime := time.Now()
			protocol := string(req.Protocol)
			listener := req.ListenerName

			activeConnections.WithLabelValues(protocol, listener).Inc()
			defer activeConnections.WithLabelValues(protocol, listener).Dec()

			resp, err := next(ctx, req)

			duration := time.Since(startTime)
			requestDuration.WithLabelValues(protocol, listener).Observe(duration.Seconds())

			status := "200"
			if err != nil {
				status = "500"
			} else if resp != nil {
				status = string(rune(resp.StatusCode))
			}
			requestsTotal.WithLabelValues(protocol, listener, status).Inc()

			return resp, err
		}
	}
}

func LoggingMiddleware(logger *logging.Logger) Middleware {
	if logger == nil {
		logger = logging.Default()
	}
	return func(next HandlerFunc) HandlerFunc {
		return func(ctx context.Context, req *ProxyRequest) (*ProxyResponse, error) {
			startTime := time.Now()
			logger.WithFields(logging.Fields{
				"protocol":     req.Protocol,
				"listener":     req.ListenerName,
				"source_addr":  req.SourceAddr,
				"trace_id":     req.TraceID,
			}).Debug("Processing request")

			resp, err := next(ctx, req)

			duration := time.Since(startTime)
			fields := logging.Fields{
				"duration_ms": duration.Milliseconds(),
				"protocol":    req.Protocol,
				"listener":    req.ListenerName,
				"source_addr": req.SourceAddr,
				"trace_id":    req.TraceID,
			}

			if resp != nil {
				fields["status_code"] = resp.StatusCode
				fields["target_addr"] = resp.TargetAddr
			}

			if err != nil {
				fields["error"] = err.Error()
				logger.WithFields(fields).Error("Request failed")
			} else {
				logger.WithFields(fields).Info("Request completed")
			}

			return resp, err
		}
	}
}

func TrafficManagementMiddleware(trafficManager *traffic.Manager) Middleware {
	return func(next HandlerFunc) HandlerFunc {
		return func(ctx context.Context, req *ProxyRequest) (*ProxyResponse, error) {
			if trafficManager == nil || req.HTTPRequest == nil {
				return next(ctx, req)
			}

			endpoint, routeTarget, err := trafficManager.HandleRequest(req.HTTPRequest)
			if err != nil {
				trafficManager.RecordResult(false)
				return nil, err
			}

			if endpoint != nil {
				req.DestAddr = endpoint.Addr
			}

			resp, err := next(ctx, req)

			success := err == nil && resp != nil && resp.StatusCode < 500
			trafficManager.RecordResult(success)

			if resp != nil {
				resp.TrafficStats = &TrafficStats{
					LoadBalancerUsed: fmt.Sprintf("%T", trafficManager.GetLoadBalancer()),
				}
				if routeTarget != nil {
					resp.TrafficStats.RouteTarget = routeTarget.Addr
				}
			}

			return resp, err
		}
	}
}

func TimeoutMiddleware(timeout time.Duration) Middleware {
	return func(next HandlerFunc) HandlerFunc {
		return func(ctx context.Context, req *ProxyRequest) (*ProxyResponse, error) {
			if timeout <= 0 {
				return next(ctx, req)
			}

			ctx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()

			done := make(chan struct{})
			var resp *ProxyResponse
			var err error

			go func() {
				resp, err = next(ctx, req)
				close(done)
			}()

			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-done:
				return resp, err
			}
		}
	}
}
