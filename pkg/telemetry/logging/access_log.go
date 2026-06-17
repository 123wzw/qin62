package logging

import (
	"net/http"
	"strconv"
	"time"

	commonlog "github.com/lightmesh/lightmesh/pkg/common/logging"
	"github.com/lightmesh/lightmesh/pkg/telemetry/tracing"
)

type AccessLogConfig struct {
	IncludeRequestID  bool
	IncludeTraceID    bool
	IncludeUserAgent  bool
	IncludeReferer    bool
	IncludeRemoteAddr bool
}

func DefaultAccessLogConfig() AccessLogConfig {
	return AccessLogConfig{
		IncludeRequestID:  true,
		IncludeTraceID:    true,
		IncludeUserAgent:  true,
		IncludeReferer:    true,
		IncludeRemoteAddr: true,
	}
}

type AccessLogEntry struct {
	Timestamp    time.Time
	Service      string
	Namespace    string
	Method       string
	Path         string
	Query        string
	StatusCode   int
	Latency      time.Duration
	RemoteAddr   string
	UserAgent    string
	Referer      string
	TraceID      string
	SpanID       string
	RequestID    string
	ClientIP     string
	Protocol     string
	Host         string
	BytesSent    int
	BytesReceived int
}

func (e *AccessLogEntry) ToFields() commonlog.Fields {
	fields := commonlog.Fields{
		"timestamp":    e.Timestamp.Format(time.RFC3339Nano),
		"service":      e.Service,
		"namespace":    e.Namespace,
		"method":       e.Method,
		"path":         e.Path,
		"status_code":  e.StatusCode,
		"latency_ms":   e.Latency.Milliseconds(),
		"protocol":     e.Protocol,
		"host":         e.Host,
		"bytes_sent":   e.BytesSent,
		"bytes_received": e.BytesReceived,
	}

	if e.Query != "" {
		fields["query"] = e.Query
	}
	if e.RemoteAddr != "" {
		fields["remote_addr"] = e.RemoteAddr
	}
	if e.UserAgent != "" {
		fields["user_agent"] = e.UserAgent
	}
	if e.Referer != "" {
		fields["referer"] = e.Referer
	}
	if e.TraceID != "" {
		fields["trace_id"] = e.TraceID
	}
	if e.SpanID != "" {
		fields["span_id"] = e.SpanID
	}
	if e.RequestID != "" {
		fields["request_id"] = e.RequestID
	}
	if e.ClientIP != "" {
		fields["client_ip"] = e.ClientIP
	}

	return fields
}

type AccessLogMiddleware struct {
	config    AccessLogConfig
	service   string
	namespace string
	logger    *commonlog.Logger
}

func NewAccessLogMiddleware(service, namespace string, config ...AccessLogConfig) *AccessLogMiddleware {
	cfg := DefaultAccessLogConfig()
	if len(config) > 0 {
		cfg = config[0]
	}

	return &AccessLogMiddleware{
		config:    cfg,
		service:   service,
		namespace: namespace,
		logger:    commonlog.Default(),
	}
}

func (m *AccessLogMiddleware) Handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()

		rw := &responseWriter{
			ResponseWriter: w,
			statusCode:     http.StatusOK,
		}

		next.ServeHTTP(rw, r)

		latency := time.Since(start)

		entry := &AccessLogEntry{
			Timestamp:    time.Now(),
			Service:      m.service,
			Namespace:    m.namespace,
			Method:       r.Method,
			Path:         r.URL.Path,
			Query:        r.URL.RawQuery,
			StatusCode:   rw.statusCode,
			Latency:      latency,
			RemoteAddr:   r.RemoteAddr,
			UserAgent:    r.UserAgent(),
			Referer:      r.Referer(),
			Protocol:     r.Proto,
			Host:         r.Host,
			BytesSent:    rw.bytesWritten,
			BytesReceived: int(r.ContentLength),
		}

		if m.config.IncludeTraceID {
			entry.TraceID = tracing.GetTraceID(r.Context())
			entry.SpanID = tracing.GetSpanID(r.Context())
		}

		if m.config.IncludeRequestID {
			entry.RequestID = r.Header.Get("X-Request-ID")
		}

		entry.ClientIP = getClientIP(r)

		m.logger.WithFields(entry.ToFields()).Info("access_log")
	})
}

type responseWriter struct {
	http.ResponseWriter
	statusCode   int
	bytesWritten int
}

func (rw *responseWriter) WriteHeader(code int) {
	rw.statusCode = code
	rw.ResponseWriter.WriteHeader(code)
}

func (rw *responseWriter) Write(b []byte) (int, error) {
	if rw.statusCode == 0 {
		rw.statusCode = http.StatusOK
	}
	n, err := rw.ResponseWriter.Write(b)
	rw.bytesWritten += n
	return n, err
}

func getClientIP(r *http.Request) string {
	if ip := r.Header.Get("X-Forwarded-For"); ip != "" {
		return ip
	}
	if ip := r.Header.Get("X-Real-IP"); ip != "" {
		return ip
	}
	return r.RemoteAddr
}

func LogAccess(r *http.Request, statusCode int, latency time.Duration, service, namespace string) {
	entry := &AccessLogEntry{
		Timestamp:  time.Now(),
		Service:    service,
		Namespace:  namespace,
		Method:     r.Method,
		Path:       r.URL.Path,
		Query:      r.URL.RawQuery,
		StatusCode: statusCode,
		Latency:    latency,
		RemoteAddr: r.RemoteAddr,
		UserAgent:  r.UserAgent(),
		Referer:    r.Referer(),
		Protocol:   r.Proto,
		Host:       r.Host,
		TraceID:    tracing.GetTraceID(r.Context()),
		SpanID:     tracing.GetSpanID(r.Context()),
		RequestID:  r.Header.Get("X-Request-ID"),
		ClientIP:   getClientIP(r),
	}

	commonlog.Default().WithFields(entry.ToFields()).Info("access_log")
}

func FormatLatency(d time.Duration) string {
	if d < time.Microsecond {
		return strconv.FormatInt(d.Nanoseconds(), 10) + "ns"
	}
	if d < time.Millisecond {
		return strconv.FormatFloat(float64(d.Microseconds()), 'f', 2, 64) + "µs"
	}
	if d < time.Second {
		return strconv.FormatFloat(float64(d.Milliseconds()), 'f', 2, 64) + "ms"
	}
	return strconv.FormatFloat(d.Seconds(), 'f', 2, 64) + "s"
}
