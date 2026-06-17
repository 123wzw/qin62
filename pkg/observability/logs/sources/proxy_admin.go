package sources

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/lightmesh/lightmesh/pkg/observability/logs"
)

type ProxyAdminSource struct {
	BaseSource
	adminAddr string
	client    *http.Client
	service   string
	namespace string
}

type ProxyLogEntry struct {
	Timestamp string `json:"timestamp"`
	Level     string `json:"level"`
	Name      string `json:"name"`
	Message   string `json:"message"`
	TraceID   string `json:"trace_id,omitempty"`
	SpanID    string `json:"span_id,omitempty"`
}

func NewProxyAdminSource(adminAddr, service, namespace string) *ProxyAdminSource {
	return &ProxyAdminSource{
		BaseSource: BaseSource{name: "proxy-admin"},
		adminAddr:  adminAddr,
		service:    service,
		namespace:  namespace,
		client: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

func (s *ProxyAdminSource) Fetch(ctx context.Context, opts FetchOptions) (logs.LogEntries, error) {
	url := fmt.Sprintf("http://%s/logs", s.adminAddr)
	if opts.Tail > 0 {
		url = fmt.Sprintf("%s?tail=%d", url, opts.Tail)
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

	return s.parseLogs(resp.Body, opts)
}

func (s *ProxyAdminSource) Stream(ctx context.Context, opts FetchOptions) (<-chan *logs.LogEntry, error) {
	out := make(chan *logs.LogEntry, 100)

	go func() {
		defer close(out)

		url := fmt.Sprintf("http://%s/logs?follow=true", s.adminAddr)
		if opts.Tail > 0 {
			url = fmt.Sprintf("%s&tail=%d", url, opts.Tail)
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return
		}

		resp, err := s.client.Do(req)
		if err != nil {
			return
		}
		defer resp.Body.Close()

		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 1024*1024), 1024*1024)

		for scanner.Scan() {
			select {
			case <-ctx.Done():
				return
			default:
			}

			line := scanner.Text()
			if entry := s.parseLogLine(line, opts); entry != nil {
				out <- entry
			}
		}
	}()

	return out, nil
}

func (s *ProxyAdminSource) parseLogs(reader io.Reader, opts FetchOptions) (logs.LogEntries, error) {
	var entries logs.LogEntries
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 1024*1024), 1024*1024)

	for scanner.Scan() {
		line := scanner.Text()
		if entry := s.parseLogLine(line, opts); entry != nil {
			entries = append(entries, entry)
		}
	}

	return entries, nil
}

func (s *ProxyAdminSource) parseLogLine(line string, opts FetchOptions) *logs.LogEntry {
	if line == "" {
		return nil
	}

	var proxyEntry ProxyLogEntry
	if err := json.Unmarshal([]byte(line), &proxyEntry); err == nil && proxyEntry.Message != "" {
		return s.convertToLogEntry(&proxyEntry, opts)
	}

	return s.parsePlainTextLog(line, opts)
}

func (s *ProxyAdminSource) convertToLogEntry(p *ProxyLogEntry, opts FetchOptions) *logs.LogEntry {
	timestamp := time.Now()
	if p.Timestamp != "" {
		if t, err := time.Parse(time.RFC3339, p.Timestamp); err == nil {
			timestamp = t
		}
	}

	level := logs.LevelInfo
	switch strings.ToLower(p.Level) {
	case "error", "err", "fatal":
		level = logs.LevelError
	case "warn", "warning":
		level = logs.LevelWarn
	case "debug":
		level = logs.LevelDebug
	case "trace":
		level = logs.LevelTrace
	}

	return &logs.LogEntry{
		Timestamp: timestamp,
		Level:     level,
		Service:   s.service,
		Namespace: s.namespace,
		Pod:       s.service,
		Source:    logs.SourceProxy,
		Message:   fmt.Sprintf("[%s] %s", p.Name, p.Message),
		TraceID:   p.TraceID,
		SpanID:    p.SpanID,
		Labels: map[string]string{
			"logger": p.Name,
		},
	}
}

func (s *ProxyAdminSource) parsePlainTextLog(line string, opts FetchOptions) *logs.LogEntry {
	level := logs.LevelInfo
	upperLine := strings.ToUpper(line)

	if strings.Contains(upperLine, "ERROR") || strings.Contains(upperLine, "ERR") || strings.Contains(upperLine, "FATAL") {
		level = logs.LevelError
	} else if strings.Contains(upperLine, "WARN") || strings.Contains(upperLine, "WARNING") {
		level = logs.LevelWarn
	} else if strings.Contains(upperLine, "DEBUG") {
		level = logs.LevelDebug
	} else if strings.Contains(upperLine, "TRACE") {
		level = logs.LevelTrace
	}

	traceID, spanID := extractTraceIDs(line)

	return &logs.LogEntry{
		Timestamp: time.Now(),
		Level:     level,
		Service:   s.service,
		Namespace: s.namespace,
		Pod:       s.service,
		Source:    logs.SourceProxy,
		Message:   line,
		TraceID:   traceID,
		SpanID:    spanID,
	}
}
