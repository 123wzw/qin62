package sources

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/lightmesh/lightmesh/pkg/observability/logs"
)

type JaegerSource struct {
	BaseSource
	jaegerURL string
	client    *http.Client
	service   string
	namespace string
}

type JaegerTrace struct {
	TraceID string          `json:"traceID"`
	Spans   []JaegerSpan    `json:"spans"`
	Process map[string]JaegerProcess `json:"processes"`
}

type JaegerSpan struct {
	TraceID    string            `json:"traceID"`
	SpanID     string            `json:"spanID"`
	OperationName string         `json:"operationName"`
	StartTime  int64             `json:"startTime"`
	Duration   int64             `json:"duration"`
	Tags       []JaegerTag       `json:"tags"`
	Logs       []JaegerSpanLog   `json:"logs"`
	ProcessID  string            `json:"processID"`
}

type JaegerTag struct {
	Key   string      `json:"key"`
	Type  string      `json:"type"`
	Value interface{} `json:"value"`
}

type JaegerSpanLog struct {
	Timestamp int64       `json:"timestamp"`
	Fields    []JaegerTag `json:"fields"`
}

type JaegerProcess struct {
	ServiceName string      `json:"serviceName"`
	Tags        []JaegerTag `json:"tags"`
}

type JaegerResponse struct {
	Data []JaegerTrace `json:"data"`
}

func NewJaegerSource(jaegerURL, service, namespace string) *JaegerSource {
	return &JaegerSource{
		BaseSource: BaseSource{name: "jaeger"},
		jaegerURL:  jaegerURL,
		service:    service,
		namespace:  namespace,
		client: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

func (s *JaegerSource) Fetch(ctx context.Context, opts FetchOptions) (logs.LogEntries, error) {
	limit := 20
	if opts.Tail > 0 {
		limit = opts.Tail
	}

	service := s.service
	if opts.Service != "" {
		service = opts.Service
	}

	url := fmt.Sprintf("%s/api/traces?service=%s&limit=%d", s.jaegerURL, service, limit)

	if opts.Since != "" {
		if d, err := time.ParseDuration(opts.Since); err == nil {
			start := time.Now().Add(-d).UnixMicro()
			url = fmt.Sprintf("%s&start=%d", url, start)
		}
	}

	if opts.TraceID != "" {
		url = fmt.Sprintf("%s/api/traces/%s", s.jaegerURL, opts.TraceID)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var jaegerResp JaegerResponse
	if err := json.NewDecoder(resp.Body).Decode(&jaegerResp); err != nil {
		return nil, fmt.Errorf("failed to decode jaeger response: %w", err)
	}

	return s.convertTracesToLogs(jaegerResp.Data, opts), nil
}

func (s *JaegerSource) Stream(ctx context.Context, opts FetchOptions) (<-chan *logs.LogEntry, error) {
	out := make(chan *logs.LogEntry, 100)

	go func() {
		defer close(out)

		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()

		lastTimestamp := time.Now().Add(-1 * time.Minute)

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				entries, err := s.fetchNewTraces(ctx, opts, lastTimestamp)
				if err != nil {
					continue
				}
				for _, entry := range entries {
					if entry.Timestamp.After(lastTimestamp) {
						lastTimestamp = entry.Timestamp
						out <- entry
					}
				}
			}
		}
	}()

	return out, nil
}

func (s *JaegerSource) fetchNewTraces(ctx context.Context, opts FetchOptions, since time.Time) (logs.LogEntries, error) {
	limit := 10
	if opts.Tail > 0 {
		limit = opts.Tail
	}

	service := s.service
	if opts.Service != "" {
		service = opts.Service
	}

	url := fmt.Sprintf("%s/api/traces?service=%s&limit=%d&start=%d",
		s.jaegerURL, service, limit, since.UnixMicro())

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var jaegerResp JaegerResponse
	if err := json.NewDecoder(resp.Body).Decode(&jaegerResp); err != nil {
		return nil, err
	}

	return s.convertTracesToLogs(jaegerResp.Data, opts), nil
}

func (s *JaegerSource) convertTracesToLogs(traces []JaegerTrace, opts FetchOptions) logs.LogEntries {
	var entries logs.LogEntries

	for _, trace := range traces {
		for _, span := range trace.Spans {
			process := trace.Process[span.ProcessID]
			serviceName := process.ServiceName
			if serviceName == "" {
				serviceName = s.service
			}

			spanEntry := &logs.LogEntry{
				Timestamp: time.UnixMicro(span.StartTime),
				Level:     logs.LevelTrace,
				Service:   serviceName,
				Namespace: s.namespace,
				Pod:       serviceName,
				Source:    logs.SourceTrace,
				Message:   fmt.Sprintf("[SPAN] %s (duration: %dµs)", span.OperationName, span.Duration),
				TraceID:   span.TraceID,
				SpanID:    span.SpanID,
				Labels: map[string]string{
					"operation":  span.OperationName,
					"duration":   fmt.Sprintf("%dµs", span.Duration),
					"trace_type": "span",
				},
			}
			entries = append(entries, spanEntry)

			for _, log := range span.Logs {
				msg := s.formatSpanLog(log)
				logEntry := &logs.LogEntry{
					Timestamp: time.UnixMicro(log.Timestamp),
					Level:     logs.LevelTrace,
					Service:   serviceName,
					Namespace: s.namespace,
					Pod:       serviceName,
					Source:    logs.SourceTrace,
					Message:   fmt.Sprintf("[LOG] %s", msg),
					TraceID:   span.TraceID,
					SpanID:    span.SpanID,
					Labels: map[string]string{
						"trace_type": "span_log",
					},
				}
				entries = append(entries, logEntry)
			}

			for _, tag := range span.Tags {
				if tag.Key == "error" {
					errorEntry := &logs.LogEntry{
						Timestamp: time.UnixMicro(span.StartTime),
						Level:     logs.LevelError,
						Service:   serviceName,
						Namespace: s.namespace,
						Pod:       serviceName,
						Source:    logs.SourceTrace,
						Message:   fmt.Sprintf("[ERROR] %s: %v", span.OperationName, tag.Value),
						TraceID:   span.TraceID,
						SpanID:    span.SpanID,
						Labels: map[string]string{
							"trace_type": "error",
							"tag_key":    tag.Key,
						},
					}
					entries = append(entries, errorEntry)
				}
			}
		}
	}

	return entries
}

func (s *JaegerSource) formatSpanLog(log JaegerSpanLog) string {
	var fields []string
	for _, field := range log.Fields {
		fields = append(fields, fmt.Sprintf("%s=%v", field.Key, field.Value))
	}
	if len(fields) == 0 {
		return "span log"
	}
	return stringsJoin(fields, ", ")
}

func stringsJoin(elems []string, sep string) string {
	result := ""
	for i, e := range elems {
		if i > 0 {
			result += sep
		}
		result += e
	}
	return result
}
