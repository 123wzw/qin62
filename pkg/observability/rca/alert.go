package rca

import (
	"context"
	"sync"
	"time"

	"github.com/lightmesh/lightmesh/pkg/observability/topology"
	"github.com/sirupsen/logrus"
)

type AlertEventType string

const (
	AlertTypeErrorRateHigh    AlertEventType = "ERROR_RATE_HIGH"
	AlertTypeLatencyHigh      AlertEventType = "LATENCY_HIGH"
	AlertTypeServiceDegraded  AlertEventType = "SERVICE_DEGRADED"
	AlertTypeRootCauseFound   AlertEventType = "ROOT_CAUSE_FOUND"
)

type AlertEvent struct {
	ID              string
	Type            AlertEventType
	Severity        SeverityLevel
	Service         string
	Namespace       string
	Summary         string
	Description     string
	Labels          map[string]string
	Annotations     map[string]string
	RCAResult       *RCAResult
	StartTime       time.Time
	LastUpdateTime  time.Time
	Value           float64
	Threshold       float64
}

type AlertHandler func(*AlertEvent)

type AlertTrigger struct {
	mu              sync.RWMutex
	engine          *RCAEngine
	graph           *topology.TopologyGraph
	logger          *logrus.Logger
	handlers        []AlertHandler
	errorRateThreshold float64
	latencyThreshold   float64
	checkInterval      time.Duration
	ctx             context.Context
	cancel          context.CancelFunc
	wg              sync.WaitGroup
	running         bool
	suppressedAlerts map[string]time.Time
	suppressDuration time.Duration
}

type AlertTriggerOption func(*AlertTrigger)

func WithErrorRateThreshold(threshold float64) AlertTriggerOption {
	return func(at *AlertTrigger) {
		at.errorRateThreshold = threshold
	}
}

func WithLatencyThreshold(threshold float64) AlertTriggerOption {
	return func(at *AlertTrigger) {
		at.latencyThreshold = threshold
	}
}

func WithCheckInterval(interval time.Duration) AlertTriggerOption {
	return func(at *AlertTrigger) {
		at.checkInterval = interval
	}
}

func WithAlertLogger(logger *logrus.Logger) AlertTriggerOption {
	return func(at *AlertTrigger) {
		at.logger = logger
	}
}

func WithSuppressDuration(duration time.Duration) AlertTriggerOption {
	return func(at *AlertTrigger) {
		at.suppressDuration = duration
	}
}

func NewAlertTrigger(engine *RCAEngine, graph *topology.TopologyGraph, opts ...AlertTriggerOption) *AlertTrigger {
	at := &AlertTrigger{
		engine:             engine,
		graph:              graph,
		logger:             logrus.StandardLogger(),
		errorRateThreshold: 0.05,
		latencyThreshold:   500.0,
		checkInterval:      30 * time.Second,
		suppressedAlerts:   make(map[string]time.Time),
		suppressDuration:   5 * time.Minute,
	}

	for _, opt := range opts {
		opt(at)
	}

	return at
}

func (at *AlertTrigger) RegisterHandler(handler AlertHandler) {
	at.mu.Lock()
	defer at.mu.Unlock()
	at.handlers = append(at.handlers, handler)
}

func (at *AlertTrigger) Start(ctx context.Context) error {
	at.mu.Lock()
	defer at.mu.Unlock()

	if at.running {
		return nil
	}

	at.ctx, at.cancel = context.WithCancel(ctx)
	at.running = true

	at.wg.Add(1)
	go at.checkLoop()

	at.logger.Info("alert trigger started")
	return nil
}

func (at *AlertTrigger) Stop() {
	at.mu.Lock()
	defer at.mu.Unlock()

	if !at.running {
		return
	}

	if at.cancel != nil {
		at.cancel()
	}
	at.wg.Wait()
	at.running = false

	at.logger.Info("alert trigger stopped")
}

func (at *AlertTrigger) checkLoop() {
	defer at.wg.Done()

	ticker := time.NewTicker(at.checkInterval)
	defer ticker.Stop()

	for {
		select {
		case <-at.ctx.Done():
			return
		case <-ticker.C:
			at.checkAllServices()
		}
	}
}

func (at *AlertTrigger) checkAllServices() {
	if at.graph == nil {
		return
	}

	nodes := at.graph.GetAllNodes()

	for _, node := range nodes {
		select {
		case <-at.ctx.Done():
			return
		default:
		}

		at.checkService(node)
	}
}

func (at *AlertTrigger) checkService(node *topology.Node) {
	at.mu.Lock()
	defer at.mu.Unlock()

	alertKey := node.Namespace + "/" + node.Name

	if lastAlert, exists := at.suppressedAlerts[alertKey]; exists {
		if time.Since(lastAlert) < at.suppressDuration {
			return
		}
		delete(at.suppressedAlerts, alertKey)
	}

	var alerts []*AlertEvent

	if node.ErrorRate >= at.errorRateThreshold {
		alerts = append(alerts, &AlertEvent{
			Type:       AlertTypeErrorRateHigh,
			Severity:   calculateErrorRateSeverity(node.ErrorRate),
			Service:    node.Name,
			Namespace:  node.Namespace,
			Summary:    "服务错误率过高",
			Description: "服务错误率超过阈值",
			Value:      node.ErrorRate,
			Threshold:  at.errorRateThreshold,
			StartTime:  time.Now(),
			Labels: map[string]string{
				"service":   node.Name,
				"namespace": node.Namespace,
				"alertname": "ErrorRateHigh",
			},
		})
	}

	if node.LatencyP99 >= at.latencyThreshold {
		alerts = append(alerts, &AlertEvent{
			Type:       AlertTypeLatencyHigh,
			Severity:   calculateLatencySeverity(node.LatencyP99),
			Service:    node.Name,
			Namespace:  node.Namespace,
			Summary:    "服务延迟过高",
			Description: "服务P99延迟超过阈值",
			Value:      node.LatencyP99,
			Threshold:  at.latencyThreshold,
			StartTime:  time.Now(),
			Labels: map[string]string{
				"service":   node.Name,
				"namespace": node.Namespace,
				"alertname": "LatencyHigh",
			},
		})
	}

	if node.HealthScore < 60 {
		alerts = append(alerts, &AlertEvent{
			Type:       AlertTypeServiceDegraded,
			Severity:   calculateHealthSeverity(node.HealthScore),
			Service:    node.Name,
			Namespace:  node.Namespace,
			Summary:    "服务健康度下降",
			Description: "服务健康度评分低于60分",
			Value:      node.HealthScore,
			Threshold:  60,
			StartTime:  time.Now(),
			Labels: map[string]string{
				"service":   node.Name,
				"namespace": node.Namespace,
				"alertname": "ServiceDegraded",
			},
		})
	}

	for _, alert := range alerts {
		alert.LastUpdateTime = alert.StartTime
		at.triggerAlert(alert)
	}

	if len(alerts) > 0 && at.engine != nil {
		go at.triggerRCA(node.Namespace, node.Name)
	}

	if len(alerts) > 0 {
		at.suppressedAlerts[alertKey] = time.Now()
	}
}

func (at *AlertTrigger) triggerAlert(alert *AlertEvent) {
	at.logger.WithFields(logrus.Fields{
		"type":      alert.Type,
		"severity":  alert.Severity,
		"service":   alert.Service,
		"namespace": alert.Namespace,
		"value":     alert.Value,
		"threshold": alert.Threshold,
	}).Warn("alert triggered")

	for _, handler := range at.handlers {
		go handler(alert)
	}
}

func (at *AlertTrigger) triggerRCA(namespace, service string) {
	if at.engine == nil {
		return
	}

	ctx := at.ctx
	if ctx == nil {
		ctx = context.Background()
	}

	result, err := at.engine.Analyze(ctx, at.graph, namespace, service)
	if err != nil {
		at.logger.WithError(err).Warn("RCA analysis failed for alert")
		return
	}

	if len(result.RootCauses) == 0 {
		return
	}

	topCause := result.GetTopRootCause()
	if topCause == nil {
		return
	}

	alert := &AlertEvent{
		Type:       AlertTypeRootCauseFound,
		Severity:   topCause.GetSeverity(),
		Service:    topCause.Service,
		Namespace:  topCause.Namespace,
		Summary:    "检测到根因服务",
		Description: "通过RCA分析定位到根因服务",
		Value:      topCause.Confidence,
		Threshold:  50,
		StartTime:  time.Now(),
		RCAResult:  result,
		Labels: map[string]string{
			"service":        topCause.Service,
			"namespace":      topCause.Namespace,
			"alertname":      "RootCauseFound",
			"anomalousService": service,
			"confidence":     formatFloat(topCause.Confidence),
		},
		Annotations: map[string]string{
			"impactScope":   formatInt(topCause.ImpactScope),
			"rootCauseRank": formatInt(topCause.Rank),
		},
	}
	alert.LastUpdateTime = alert.StartTime

	at.mu.Lock()
	handlers := make([]AlertHandler, len(at.handlers))
	copy(handlers, at.handlers)
	at.mu.Unlock()

	at.logger.WithFields(logrus.Fields{
		"rootCause":  topCause.Service,
		"confidence": topCause.Confidence,
		"rank":       topCause.Rank,
	}).Info("RCA root cause alert triggered")

	for _, handler := range handlers {
		go handler(alert)
	}
}

func calculateErrorRateSeverity(errorRate float64) SeverityLevel {
	if errorRate >= 0.5 {
		return SeverityCritical
	} else if errorRate >= 0.2 {
		return SeverityHigh
	} else if errorRate >= 0.1 {
		return SeverityMedium
	}
	return SeverityLow
}

func calculateLatencySeverity(latency float64) SeverityLevel {
	if latency >= 5000 {
		return SeverityCritical
	} else if latency >= 2000 {
		return SeverityHigh
	} else if latency >= 1000 {
		return SeverityMedium
	}
	return SeverityLow
}

func calculateHealthSeverity(healthScore float64) SeverityLevel {
	if healthScore <= 20 {
		return SeverityCritical
	} else if healthScore <= 40 {
		return SeverityHigh
	} else if healthScore <= 60 {
		return SeverityMedium
	}
	return SeverityLow
}

func formatFloat(v float64) string {
	return string(rune(int(v) + 48))
}

func formatInt(v int) string {
	return string(rune(v + 48))
}

func (at *AlertTrigger) CheckNow() []*AlertEvent {
	if at.graph == nil {
		return nil
	}

	var allAlerts []*AlertEvent
	nodes := at.graph.GetAllNodes()

	for _, node := range nodes {
		alerts := at.checkServiceNow(node)
		allAlerts = append(allAlerts, alerts...)
	}

	return allAlerts
}

func (at *AlertTrigger) checkServiceNow(node *topology.Node) []*AlertEvent {
	var alerts []*AlertEvent

	if node.ErrorRate >= at.errorRateThreshold {
		alerts = append(alerts, &AlertEvent{
			Type:       AlertTypeErrorRateHigh,
			Severity:   calculateErrorRateSeverity(node.ErrorRate),
			Service:    node.Name,
			Namespace:  node.Namespace,
			Summary:    "服务错误率过高",
			Description: "服务错误率超过阈值",
			Value:      node.ErrorRate,
			Threshold:  at.errorRateThreshold,
			StartTime:  time.Now(),
		})
	}

	if node.LatencyP99 >= at.latencyThreshold {
		alerts = append(alerts, &AlertEvent{
			Type:       AlertTypeLatencyHigh,
			Severity:   calculateLatencySeverity(node.LatencyP99),
			Service:    node.Name,
			Namespace:  node.Namespace,
			Summary:    "服务延迟过高",
			Description: "服务P99延迟超过阈值",
			Value:      node.LatencyP99,
			Threshold:  at.latencyThreshold,
			StartTime:  time.Now(),
		})
	}

	for _, alert := range alerts {
		alert.LastUpdateTime = alert.StartTime
	}

	return alerts
}
