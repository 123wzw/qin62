package rca

import (
	"math"
	"sync"
	"time"
)

type AnomalyType string

const (
	AnomalyTypeErrorRateIncrease AnomalyType = "ERROR_RATE_INCREASE"
	AnomalyTypeLatencyIncrease   AnomalyType = "LATENCY_INCREASE"
	AnomalyTypeQPSDecrease       AnomalyType = "QPS_DECREASE"
	AnomalyTypeQPSIncrease       AnomalyType = "QPS_INCREASE"
)

type Anomaly struct {
	Type        AnomalyType     `json:"type"`
	Service     string          `json:"service"`
	Namespace   string          `json:"namespace"`
	Current     float64         `json:"current"`
	Baseline    float64         `json:"baseline"`
	Deviation   float64         `json:"deviation"`
	ZScore      float64         `json:"zScore"`
	Severity    SeverityLevel   `json:"severity"`
	DetectedAt  time.Time       `json:"detectedAt"`
}

type MetricsBaseline struct {
	Mean   float64
	StdDev float64
	Min    float64
	Max    float64
	Count  int
}

type AnomalyDetector struct {
	mu              sync.RWMutex
	historyStore    map[string]*ServiceHistory
	defaultZThreshold float64
	minHistorySize  int
	maxHistorySize  int
}

type ServiceHistory struct {
	mu          sync.RWMutex
	timestamps  []time.Time
	errorRates  []float64
	latencyP99s []float64
	qpsValues   []float64
}

func NewAnomalyDetector() *AnomalyDetector {
	return &AnomalyDetector{
		historyStore:     make(map[string]*ServiceHistory),
		defaultZThreshold: 2.0,
		minHistorySize:   5,
		maxHistorySize:   1000,
	}
}

func (ad *AnomalyDetector) WithZThreshold(threshold float64) *AnomalyDetector {
	ad.defaultZThreshold = threshold
	return ad
}

func (ad *AnomalyDetector) WithMinHistorySize(size int) *AnomalyDetector {
	ad.minHistorySize = size
	return ad
}

func (ad *AnomalyDetector) WithMaxHistorySize(size int) *AnomalyDetector {
	ad.maxHistorySize = size
	return ad
}

func (ad *AnomalyDetector) RecordMetrics(namespace, service string, errorRate, latencyP99, qps float64) {
	ad.mu.Lock()

	key := namespace + "/" + service
	history, exists := ad.historyStore[key]
	if !exists {
		history = &ServiceHistory{}
		ad.historyStore[key] = history
	}

	ad.mu.Unlock()

	history.mu.Lock()
	defer history.mu.Unlock()

	now := time.Now()
	history.timestamps = append(history.timestamps, now)
	history.errorRates = append(history.errorRates, errorRate)
	history.latencyP99s = append(history.latencyP99s, latencyP99)
	history.qpsValues = append(history.qpsValues, qps)

	if len(history.timestamps) > ad.maxHistorySize {
		trimIdx := len(history.timestamps) - ad.maxHistorySize
		history.timestamps = history.timestamps[trimIdx:]
		history.errorRates = history.errorRates[trimIdx:]
		history.latencyP99s = history.latencyP99s[trimIdx:]
		history.qpsValues = history.qpsValues[trimIdx:]
	}
}

func (ad *AnomalyDetector) DetectAnomalies(namespace, service string) []*Anomaly {
	ad.mu.RLock()
	history, exists := ad.historyStore[namespace+"/"+service]
	ad.mu.RUnlock()

	if !exists {
		return nil
	}

	history.mu.RLock()
	defer history.mu.RUnlock()

	if len(history.errorRates) < ad.minHistorySize {
		return nil
	}

	var anomalies []*Anomaly

	currentErrorRate := history.errorRates[len(history.errorRates)-1]
	errorBaseline := calculateBaseline(history.errorRates[:len(history.errorRates)-1])
	if errorAnomaly := ad.checkErrorRateAnomaly(namespace, service, currentErrorRate, errorBaseline); errorAnomaly != nil {
		anomalies = append(anomalies, errorAnomaly)
	}

	currentLatency := history.latencyP99s[len(history.latencyP99s)-1]
	latencyBaseline := calculateBaseline(history.latencyP99s[:len(history.latencyP99s)-1])
	if latencyAnomaly := ad.checkLatencyAnomaly(namespace, service, currentLatency, latencyBaseline); latencyAnomaly != nil {
		anomalies = append(anomalies, latencyAnomaly)
	}

	currentQPS := history.qpsValues[len(history.qpsValues)-1]
	qpsBaseline := calculateBaseline(history.qpsValues[:len(history.qpsValues)-1])
	if qpsAnomalies := ad.checkQPSAnomalies(namespace, service, currentQPS, qpsBaseline); qpsAnomalies != nil {
		anomalies = append(anomalies, qpsAnomalies...)
	}

	return anomalies
}

func (ad *AnomalyDetector) checkErrorRateAnomaly(namespace, service string, current float64, baseline MetricsBaseline) *Anomaly {
	if baseline.StdDev == 0 {
		if current > baseline.Mean && current > 0.01 {
			return &Anomaly{
				Type:       AnomalyTypeErrorRateIncrease,
				Service:    service,
				Namespace:  namespace,
				Current:    current,
				Baseline:   baseline.Mean,
				Deviation:  current - baseline.Mean,
				ZScore:     0,
				Severity:   SeverityMedium,
				DetectedAt: time.Now(),
			}
		}
		return nil
	}

	zScore := (current - baseline.Mean) / baseline.StdDev

	if zScore >= ad.defaultZThreshold && current > baseline.Mean {
		return &Anomaly{
			Type:       AnomalyTypeErrorRateIncrease,
			Service:    service,
			Namespace:  namespace,
			Current:    current,
			Baseline:   baseline.Mean,
			Deviation:  current - baseline.Mean,
			ZScore:     zScore,
			Severity:   calculateSeverity(zScore),
			DetectedAt: time.Now(),
		}
	}

	return nil
}

func (ad *AnomalyDetector) checkLatencyAnomaly(namespace, service string, current float64, baseline MetricsBaseline) *Anomaly {
	if baseline.StdDev == 0 {
		if current > baseline.Mean*1.5 && baseline.Mean > 0 {
			return &Anomaly{
				Type:       AnomalyTypeLatencyIncrease,
				Service:    service,
				Namespace:  namespace,
				Current:    current,
				Baseline:   baseline.Mean,
				Deviation:  current - baseline.Mean,
				ZScore:     0,
				Severity:   SeverityMedium,
				DetectedAt: time.Now(),
			}
		}
		return nil
	}

	zScore := (current - baseline.Mean) / baseline.StdDev

	if zScore >= ad.defaultZThreshold && current > baseline.Mean {
		return &Anomaly{
			Type:       AnomalyTypeLatencyIncrease,
			Service:    service,
			Namespace:  namespace,
			Current:    current,
			Baseline:   baseline.Mean,
			Deviation:  current - baseline.Mean,
			ZScore:     zScore,
			Severity:   calculateSeverity(zScore),
			DetectedAt: time.Now(),
		}
	}

	return nil
}

func (ad *AnomalyDetector) checkQPSAnomalies(namespace, service string, current float64, baseline MetricsBaseline) []*Anomaly {
	var anomalies []*Anomaly

	if baseline.StdDev == 0 {
		return anomalies
	}

	zScore := (current - baseline.Mean) / baseline.StdDev

	if zScore <= -ad.defaultZThreshold && current < baseline.Mean {
		anomalies = append(anomalies, &Anomaly{
			Type:       AnomalyTypeQPSDecrease,
			Service:    service,
			Namespace:  namespace,
			Current:    current,
			Baseline:   baseline.Mean,
			Deviation:  current - baseline.Mean,
			ZScore:     math.Abs(zScore),
			Severity:   calculateSeverity(math.Abs(zScore)),
			DetectedAt: time.Now(),
		})
	}

	if zScore >= ad.defaultZThreshold && current > baseline.Mean {
		anomalies = append(anomalies, &Anomaly{
			Type:       AnomalyTypeQPSIncrease,
			Service:    service,
			Namespace:  namespace,
			Current:    current,
			Baseline:   baseline.Mean,
			Deviation:  current - baseline.Mean,
			ZScore:     zScore,
			Severity:   calculateSeverity(zScore),
			DetectedAt: time.Now(),
		})
	}

	return anomalies
}

func (ad *AnomalyDetector) GetErrorRateBaseline(namespace, service string) (MetricsBaseline, bool) {
	ad.mu.RLock()
	history, exists := ad.historyStore[namespace+"/"+service]
	ad.mu.RUnlock()

	if !exists {
		return MetricsBaseline{}, false
	}

	history.mu.RLock()
	defer history.mu.RUnlock()

	if len(history.errorRates) < ad.minHistorySize {
		return MetricsBaseline{}, false
	}

	return calculateBaseline(history.errorRates), true
}

func (ad *AnomalyDetector) GetLatencyBaseline(namespace, service string) (MetricsBaseline, bool) {
	ad.mu.RLock()
	history, exists := ad.historyStore[namespace+"/"+service]
	ad.mu.RUnlock()

	if !exists {
		return MetricsBaseline{}, false
	}

	history.mu.RLock()
	defer history.mu.RUnlock()

	if len(history.latencyP99s) < ad.minHistorySize {
		return MetricsBaseline{}, false
	}

	return calculateBaseline(history.latencyP99s), true
}

func (ad *AnomalyDetector) GetQPSBaseline(namespace, service string) (MetricsBaseline, bool) {
	ad.mu.RLock()
	history, exists := ad.historyStore[namespace+"/"+service]
	ad.mu.RUnlock()

	if !exists {
		return MetricsBaseline{}, false
	}

	history.mu.RLock()
	defer history.mu.RUnlock()

	if len(history.qpsValues) < ad.minHistorySize {
		return MetricsBaseline{}, false
	}

	return calculateBaseline(history.qpsValues), true
}

func (ad *AnomalyDetector) IsServiceAnomalous(namespace, service string) bool {
	anomalies := ad.DetectAnomalies(namespace, service)
	return len(anomalies) > 0
}

func (ad *AnomalyDetector) GetAnomalyScore(namespace, service string) float64 {
	anomalies := ad.DetectAnomalies(namespace, service)
	if len(anomalies) == 0 {
		return 0
	}

	var maxZScore float64
	for _, a := range anomalies {
		if a.ZScore > maxZScore {
			maxZScore = a.ZScore
		}
	}

	return maxZScore
}

func calculateBaseline(values []float64) MetricsBaseline {
	if len(values) == 0 {
		return MetricsBaseline{}
	}

	var sum float64
	var min, max float64
	min = math.MaxFloat64
	max = -math.MaxFloat64

	for _, v := range values {
		sum += v
		if v < min {
			min = v
		}
		if v > max {
			max = v
		}
	}

	mean := sum / float64(len(values))

	var varianceSum float64
	for _, v := range values {
		diff := v - mean
		varianceSum += diff * diff
	}
	variance := varianceSum / float64(len(values))
	stdDev := math.Sqrt(variance)

	return MetricsBaseline{
		Mean:   mean,
		StdDev: stdDev,
		Min:    min,
		Max:    max,
		Count:  len(values),
	}
}

func CalculateZScore(value, mean, stdDev float64) float64 {
	if stdDev == 0 {
		if value > mean {
			return 10
		}
		return 0
	}
	return (value - mean) / stdDev
}
