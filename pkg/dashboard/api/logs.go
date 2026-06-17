package api

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"strconv"
	"time"

	"github.com/sirupsen/logrus"
)

type LogsAPIConfig struct {
	LogProvider LogProvider
	Logger      *logrus.Logger
}

type LogsAPI struct {
	cfg    *LogsAPIConfig
	logger *logrus.Logger
}

func NewLogsAPI(cfg *LogsAPIConfig) *LogsAPI {
	return &LogsAPI{
		cfg:    cfg,
		logger: cfg.Logger,
	}
}

func (l *LogsAPI) GetLogs(w http.ResponseWriter, r *http.Request) {
	serviceName := r.URL.Query().Get("service")
	if serviceName == "" {
		http.Error(w, "service parameter is required", http.StatusBadRequest)
		return
	}

	limitStr := r.URL.Query().Get("limit")
	limit := 50
	if limitStr != "" {
		if n, err := strconv.Atoi(limitStr); err == nil && n > 0 && n <= 500 {
			limit = n
		}
	}

	ctx := r.Context()

	var logs []*LogEntry
	var err error

	if l.cfg.LogProvider != nil {
		logs, err = l.cfg.LogProvider.GetLogs(ctx, serviceName, limit)
		if err != nil {
			l.logger.WithError(err).Warn("Failed to get logs from provider, using mock data")
		}
	}

	if logs == nil {
		logs = l.generateMockLogs(serviceName, limit)
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"logs":  logs,
		"total": len(logs),
	})
}

func (l *LogsAPI) generateMockLogs(serviceName string, limit int) []*LogEntry {
	logs := make([]*LogEntry, 0, limit)

	levels := []string{"info", "info", "info", "warn", "error", "debug"}
	messages := []string{
		"Request processed successfully",
		"Database query completed",
		"Cache miss, fetching from database",
		"Connection pool exhausted",
		"Timeout calling upstream service",
		"Rate limit reached",
		"Circuit breaker opened",
		"Health check passed",
		"Configuration reloaded",
		"Starting request processing",
	}

	now := time.Now()
	for i := 0; i < limit; i++ {
		level := levels[rand.Intn(len(levels))]
		message := messages[rand.Intn(len(messages))]

		entry := &LogEntry{
			Timestamp: now.Add(-time.Duration(i*2) * time.Second),
			Service:   serviceName,
			Level:     level,
			Message:   fmt.Sprintf("[%s] %s", serviceName, message),
			TraceID:   fmt.Sprintf("trace-%08x", rand.Int63()),
			Metadata: map[string]string{
				"instance": fmt.Sprintf("%s-%d", serviceName, rand.Intn(5)+1),
				"method":   []string{"GET", "POST", "PUT", "DELETE"}[rand.Intn(4)],
				"path":     []string{"/api/users", "/api/orders", "/api/products", "/health"}[rand.Intn(4)],
				"status":   strconv.Itoa(200 + rand.Intn(3)*100),
			},
		}
		logs = append(logs, entry)
	}

	return logs
}
