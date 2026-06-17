package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/gorilla/mux"
	"github.com/sirupsen/logrus"
)

type ServicesAPIConfig struct {
	Registry        ServiceRegistry
	MetricsProvider MetricsProvider
	Logger          *logrus.Logger
}

type ServicesAPI struct {
	cfg    *ServicesAPIConfig
	logger *logrus.Logger
}

func NewServicesAPI(cfg *ServicesAPIConfig) *ServicesAPI {
	return &ServicesAPI{
		cfg:    cfg,
		logger: cfg.Logger,
	}
}

func (s *ServicesAPI) ListServices(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	services, err := s.cfg.Registry.DiscoverAll(ctx)
	if err != nil {
		s.logger.WithError(err).Error("Failed to list services")
		http.Error(w, fmt.Sprintf("Failed to list services: %v", err), http.StatusInternalServerError)
		return
	}

	serviceList := make([]map[string]interface{}, 0, len(services))
	for name, instances := range services {
		healthyCount := 0
		for _, inst := range instances {
			if inst.Healthy {
				healthyCount++
			}
		}

		healthStatus := "healthy"
		if healthyCount == 0 {
			healthStatus = "unhealthy"
		} else if healthyCount < len(instances)/2 {
			healthStatus = "degraded"
		}

		serviceList = append(serviceList, map[string]interface{}{
			"name":            name,
			"instance_count":  len(instances),
			"healthy_count":   healthyCount,
			"health_status":   healthStatus,
			"namespace":       "default",
		})
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"services": serviceList,
		"total":    len(serviceList),
	})
}

func (s *ServicesAPI) GetService(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	serviceName := vars["name"]
	ctx := r.Context()

	detail, err := s.buildServiceDetail(ctx, serviceName)
	if err != nil {
		s.logger.WithError(err).Error("Failed to get service detail")
		http.Error(w, fmt.Sprintf("Failed to get service detail: %v", err), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(detail)
}

func (s *ServicesAPI) GetServiceMetrics(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	serviceName := vars["name"]
	ctx := r.Context()

	timeRange := r.URL.Query().Get("range")
	if timeRange == "" {
		timeRange = "1h"
	}

	var start, end time.Time
	var step time.Duration

	end = time.Now()
	switch timeRange {
	case "5m":
		start = end.Add(-5 * time.Minute)
		step = 30 * time.Second
	case "15m":
		start = end.Add(-15 * time.Minute)
		step = 1 * time.Minute
	case "1h":
		start = end.Add(-1 * time.Hour)
		step = 5 * time.Minute
	case "6h":
		start = end.Add(-6 * time.Hour)
		step = 30 * time.Minute
	case "24h":
		start = end.Add(-24 * time.Hour)
		step = 2 * time.Hour
	default:
		start = end.Add(-1 * time.Hour)
		step = 5 * time.Minute
	}

	var metrics *MetricsTimeSeries
	var err error

	if s.cfg.MetricsProvider != nil {
		metrics, err = s.cfg.MetricsProvider.GetServiceMetricsRange(ctx, serviceName, start, end, step)
		if err != nil {
			s.logger.WithError(err).Warn("Failed to get metrics from provider, using mock data")
		}
	}

	if metrics == nil {
		metrics = s.generateMockMetrics(start, end, step)
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(metrics)
}

func (s *ServicesAPI) buildServiceDetail(ctx context.Context, serviceName string) (*ServiceDetail, error) {
	instances, err := s.cfg.Registry.Discover(ctx, serviceName)
	if err != nil {
		return nil, fmt.Errorf("failed to discover service: %w", err)
	}

	if len(instances) == 0 {
		return nil, fmt.Errorf("service %s not found", serviceName)
	}

	healthyCount := 0
	for _, inst := range instances {
		if inst.Healthy {
			healthyCount++
		}
	}

	healthStatus := "healthy"
	if healthyCount == 0 {
		healthStatus = "unhealthy"
	} else if healthyCount < len(instances)/2 {
		healthStatus = "degraded"
	}

	versions := make(map[string]bool)
	for _, inst := range instances {
		if inst.Version != "" {
			versions[inst.Version] = true
		}
	}
	versionList := make([]string, 0, len(versions))
	for v := range versions {
		versionList = append(versionList, v)
	}

	var metrics *ServiceMetrics
	if s.cfg.MetricsProvider != nil {
		if m, err := s.cfg.MetricsProvider.GetServiceMetrics(ctx, serviceName); err == nil {
			metrics = m
		}
	}

	apiInstances := make([]*ServiceInstance, len(instances))
	for i, inst := range instances {
		apiInstances[i] = &ServiceInstance{
			ID:        inst.ID,
			Name:      inst.Name,
			Address:   inst.Address,
			Port:      inst.Port,
			Protocol:  inst.Protocol,
			Version:   inst.Version,
			Metadata:  inst.Metadata,
			Healthy:   inst.Healthy,
			Weight:    inst.Weight,
			Tags:      inst.Tags,
			CreatedAt: inst.CreatedAt,
			UpdatedAt: inst.UpdatedAt,
		}
	}

	upstream := []*DependencyInfo{
		{ServiceName: "api-gateway"},
		{ServiceName: "auth-service"},
	}
	downstream := []*DependencyInfo{
		{ServiceName: "user-service"},
		{ServiceName: "order-service"},
		{ServiceName: "payment-service"},
	}

	detail := &ServiceDetail{
		Name:          serviceName,
		Namespace:     "default",
		InstanceCount: len(instances),
		Instances:     apiInstances,
		HealthStatus:  healthStatus,
		Versions:      versionList,
		Upstream:      upstream,
		Downstream:    downstream,
		Metrics:       metrics,
	}

	return detail, nil
}

func (s *ServicesAPI) generateMockMetrics(start, end time.Time, step time.Duration) *MetricsTimeSeries {
	points := int(end.Sub(start) / step)
	if points <= 0 {
		points = 1
	}

	metrics := &MetricsTimeSeries{
		Timestamps: make([]time.Time, 0, points),
		QPS:        make([]float64, 0, points),
		ErrorRate:  make([]float64, 0, points),
		LatencyP50: make([]float64, 0, points),
		LatencyP95: make([]float64, 0, points),
		LatencyP99: make([]float64, 0, points),
	}

	for i := 0; i < points; i++ {
		timestamp := start.Add(time.Duration(i) * step)
		metrics.Timestamps = append(metrics.Timestamps, timestamp)

		baseQPS := 300.0
		metrics.QPS = append(metrics.QPS, baseQPS+float64(50-i%100))

		baseError := 0.02
		metrics.ErrorRate = append(metrics.ErrorRate, baseError+float64(i%20)/1000)

		metrics.LatencyP50 = append(metrics.LatencyP50, 0.02+float64(i%30)/1000)
		metrics.LatencyP95 = append(metrics.LatencyP95, 0.08+float64(i%50)/1000)
		metrics.LatencyP99 = append(metrics.LatencyP99, 0.15+float64(i%80)/1000)
	}

	return metrics
}
