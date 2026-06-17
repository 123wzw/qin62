package sources

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	consulapi "github.com/hashicorp/consul/api"
	"github.com/lightmesh/lightmesh/pkg/observability/logs"
)

type ConsulSource struct {
	BaseSource
	consulClient *consulapi.Client
	service      string
	namespace    string
	httpClient   *http.Client
}

func NewConsulSource(consulAddr, service, namespace string) (*ConsulSource, error) {
	config := consulapi.DefaultConfig()
	config.Address = consulAddr

	client, err := consulapi.NewClient(config)
	if err != nil {
		return nil, fmt.Errorf("failed to create consul client: %w", err)
	}

	return &ConsulSource{
		BaseSource:   BaseSource{name: "consul"},
		consulClient: client,
		service:      service,
		namespace:    namespace,
		httpClient: &http.Client{
			Timeout: 10 * time.Second,
		},
	}, nil
}

func (s *ConsulSource) Fetch(ctx context.Context, opts FetchOptions) (logs.LogEntries, error) {
	serviceName := s.service
	if opts.Service != "" {
		serviceName = opts.Service
	}

	services, _, err := s.consulClient.Health().Service(serviceName, "", false, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to get service from consul: %w", err)
	}

	var entries logs.LogEntries
	for _, svc := range services {
		serviceEntries, err := s.fetchServiceLogs(ctx, svc.Service, opts)
		if err != nil {
			continue
		}
		entries = append(entries, serviceEntries...)
	}

	return entries, nil
}

func (s *ConsulSource) Stream(ctx context.Context, opts FetchOptions) (<-chan *logs.LogEntry, error) {
	serviceName := s.service
	if opts.Service != "" {
		serviceName = opts.Service
	}

	services, _, err := s.consulClient.Health().Service(serviceName, "", false, nil)
	if err != nil {
		return nil, err
	}

	if len(services) == 0 {
		return nil, fmt.Errorf("no service instances found for %s", serviceName)
	}

	out := make(chan *logs.LogEntry, 100)

	for _, svc := range services {
		go func(svc *consulapi.AgentService) {
			defer func() {
				if r := recover(); r != nil {
				}
			}()
			s.streamServiceLogs(ctx, svc, opts, out)
		}(svc.Service)
	}

	go func() {
		<-ctx.Done()
		close(out)
	}()

	return out, nil
}

func (s *ConsulSource) fetchServiceLogs(ctx context.Context, svc *consulapi.AgentService, opts FetchOptions) (logs.LogEntries, error) {
	logEndpoint := s.getLogEndpoint(svc)
	if logEndpoint == "" {
		return nil, fmt.Errorf("no log endpoint available")
	}

	url := fmt.Sprintf("%s?tail=%d", logEndpoint, opts.Tail)
	if opts.Tail == 0 {
		url = fmt.Sprintf("%s?lines=100", logEndpoint)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var entries logs.LogEntries
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 1024*1024), 1024*1024)

	for scanner.Scan() {
		line := scanner.Text()
		if entry := s.parseLogLine(line, svc, opts); entry != nil {
			entries = append(entries, entry)
		}
	}

	return entries, nil
}

func (s *ConsulSource) streamServiceLogs(ctx context.Context, svc *consulapi.AgentService, opts FetchOptions, out chan<- *logs.LogEntry) {
	logEndpoint := s.getLogEndpoint(svc)
	if logEndpoint == "" {
		return
	}

	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	var lastLine string

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			url := fmt.Sprintf("%s?lines=50", logEndpoint)
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
			if err != nil {
				continue
			}

			resp, err := s.httpClient.Do(req)
			if err != nil {
				continue
			}

			lines := make([]string, 0)
			scanner := bufio.NewScanner(resp.Body)
			scanner.Buffer(make([]byte, 1024*1024), 1024*1024)

			for scanner.Scan() {
				lines = append(lines, scanner.Text())
			}
			resp.Body.Close()

			foundLast := false
			for _, line := range lines {
				if line == lastLine {
					foundLast = true
					continue
				}
				if foundLast || lastLine == "" {
					if entry := s.parseLogLine(line, svc, opts); entry != nil {
						out <- entry
					}
				}
			}

			if len(lines) > 0 {
				lastLine = lines[len(lines)-1]
			}
		}
	}
}

func (s *ConsulSource) getLogEndpoint(svc *consulapi.AgentService) string {
	for k, v := range svc.Meta {
		if strings.ToLower(k) == "log_endpoint" || strings.ToLower(k) == "logs" {
			return v
		}
	}

	if svc.Port > 0 {
		return fmt.Sprintf("http://%s:%d/logs", svc.Address, svc.Port)
	}

	return ""
}

func (s *ConsulSource) parseLogLine(line string, svc *consulapi.AgentService, opts FetchOptions) *logs.LogEntry {
	if line == "" {
		return nil
	}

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
		Service:   svc.Service,
		Namespace: s.namespace,
		Pod:       fmt.Sprintf("%s-%s", svc.Service, svc.ID[:8]),
		Source:    logs.SourceApp,
		Message:   line,
		TraceID:   traceID,
		SpanID:    spanID,
		Labels: map[string]string{
			"consul_id":   svc.ID,
			"consul_node": svc.Service,
		},
	}
}
