package rca

import (
	"sort"
	"time"
)

type SeverityLevel string

const (
	SeverityCritical SeverityLevel = "CRITICAL"
	SeverityHigh     SeverityLevel = "HIGH"
	SeverityMedium   SeverityLevel = "MEDIUM"
	SeverityLow      SeverityLevel = "LOW"
)

type EvidenceType string

const (
	EvidenceTypeErrorRateSpike   EvidenceType = "ERROR_RATE_SPIKE"
	EvidenceTypeLatencySpike     EvidenceType = "LATENCY_SPIKE"
	EvidenceTypeQPSDrop          EvidenceType = "QPS_DROP"
	EvidenceTypeDependencyIssue  EvidenceType = "DEPENDENCY_ISSUE"
	EvidenceTypeDownstreamImpact EvidenceType = "DOWNSTREAM_IMPACT"
	EvidenceTypeUpstreamRoot     EvidenceType = "UPSTREAM_ROOT"
)

type Evidence struct {
	Type        EvidenceType  `json:"type"`
	Description string        `json:"description"`
	Severity    SeverityLevel `json:"severity"`
	Value       float64       `json:"value"`
	Baseline    float64       `json:"baseline"`
	ZScore      float64       `json:"zScore,omitempty"`
	Service     string        `json:"service"`
	Namespace   string        `json:"namespace"`
}

type ImpactNode struct {
	Service   string  `json:"service"`
	Namespace string  `json:"namespace"`
	Impact    float64 `json:"impact"`
	Depth     int     `json:"depth"`
}

type ImpactPath struct {
	Nodes  []ImpactNode `json:"nodes"`
	Impact float64      `json:"impact"`
}

type Recommendation struct {
	Priority    int    `json:"priority"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Action      string `json:"action"`
}

type RootCause struct {
	Service       string             `json:"service"`
	Namespace     string             `json:"namespace"`
	Confidence    float64            `json:"confidence"`
	Rank          int                `json:"rank"`
	Evidences     []*Evidence        `json:"evidences"`
	ImpactPaths   []*ImpactPath      `json:"impactPaths"`
	ImpactScope   int                `json:"impactScope"`
	DependencyDepth int              `json:"dependencyDepth"`
	Recommendations []*Recommendation `json:"recommendations"`
}

type RCAResult struct {
	AnomalousService string       `json:"anomalousService"`
	AnomalousNamespace string     `json:"anomalousNamespace"`
	RootCauses       []*RootCause `json:"rootCauses"`
	AnalyzedAt       time.Time    `json:"analyzedAt"`
	DurationMs       int64        `json:"durationMs"`
	TotalImpactScope int          `json:"totalImpactScope"`
}

func (r *RCAResult) SortByConfidence() {
	sort.Slice(r.RootCauses, func(i, j int) bool {
		return r.RootCauses[i].Confidence > r.RootCauses[j].Confidence
	})
	for i, rc := range r.RootCauses {
		rc.Rank = i + 1
	}
}

func (r *RCAResult) GetTopRootCause() *RootCause {
	if len(r.RootCauses) == 0 {
		return nil
	}
	return r.RootCauses[0]
}

func (r *RCAResult) GetCriticalRootCauses() []*RootCause {
	var result []*RootCause
	for _, rc := range r.RootCauses {
		if rc.Confidence >= 70 {
			result = append(result, rc)
		}
	}
	return result
}

func (rc *RootCause) GetTopEvidence() *Evidence {
	if len(rc.Evidences) == 0 {
		return nil
	}
	severityOrder := map[SeverityLevel]int{
		SeverityCritical: 4,
		SeverityHigh:     3,
		SeverityMedium:   2,
		SeverityLow:      1,
	}

	top := rc.Evidences[0]
	for _, e := range rc.Evidences {
		if severityOrder[e.Severity] > severityOrder[top.Severity] {
			top = e
		}
	}
	return top
}

func (rc *RootCause) GetTopRecommendations(limit int) []*Recommendation {
	sorted := make([]*Recommendation, len(rc.Recommendations))
	copy(sorted, rc.Recommendations)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].Priority < sorted[j].Priority
	})

	if limit > 0 && len(sorted) > limit {
		sorted = sorted[:limit]
	}
	return sorted
}

func (rc *RootCause) GetSeverity() SeverityLevel {
	if rc.Confidence >= 80 {
		return SeverityCritical
	} else if rc.Confidence >= 60 {
		return SeverityHigh
	} else if rc.Confidence >= 40 {
		return SeverityMedium
	}
	return SeverityLow
}

func calculateSeverity(zScore float64) SeverityLevel {
	if zScore >= 3.0 {
		return SeverityCritical
	} else if zScore >= 2.0 {
		return SeverityHigh
	} else if zScore >= 1.0 {
		return SeverityMedium
	}
	return SeverityLow
}

func generateRecommendations(rootCause *RootCause) []*Recommendation {
	var recs []*Recommendation

	for _, evidence := range rootCause.Evidences {
		switch evidence.Type {
		case EvidenceTypeErrorRateSpike:
			recs = append(recs, &Recommendation{
				Priority:    1,
				Title:       "检查错误日志",
				Description: "错误率显著上升，需要检查服务的错误日志定位具体问题",
				Action:      "查看服务最近的错误日志，检查异常堆栈信息",
			})
			recs = append(recs, &Recommendation{
				Priority:    2,
				Title:       "检查依赖服务状态",
				Description: "错误率上升可能由下游依赖服务故障引起",
				Action:      "检查该服务依赖的所有下游服务健康状态",
			})

		case EvidenceTypeLatencySpike:
			recs = append(recs, &Recommendation{
				Priority:    1,
				Title:       "检查服务性能",
				Description: "延迟显著增加，需要排查性能瓶颈",
				Action:      "分析服务的CPU、内存使用情况，检查是否有慢查询或资源竞争",
			})
			recs = append(recs, &Recommendation{
				Priority:    2,
				Title:       "检查数据库性能",
				Description: "延迟突增可能与数据库性能相关",
				Action:      "检查数据库连接池、慢查询日志、索引使用情况",
			})

		case EvidenceTypeQPSDrop:
			recs = append(recs, &Recommendation{
				Priority:    1,
				Title:       "检查上游服务状态",
				Description: "QPS下降可能是上游服务故障导致流量减少",
				Action:      "检查上游调用方服务的健康状态和错误率",
			})

		case EvidenceTypeDependencyIssue:
			recs = append(recs, &Recommendation{
				Priority:    1,
				Title:       "验证依赖服务可用性",
				Description: "依赖服务可能存在问题",
				Action:      "检查依赖服务的健康检查端点和最近的部署变更",
			})
		}
	}

	if rootCause.ImpactScope > 5 {
		recs = append(recs, &Recommendation{
			Priority:    1,
			Title:       "考虑熔断降级",
			Description: "影响范围较大，建议启用熔断机制防止故障扩散",
			Action:      "启用断路器，设置合理的降级策略",
		})
	}

	sort.Slice(recs, func(i, j int) bool {
		return recs[i].Priority < recs[j].Priority
	})

	seen := make(map[string]bool)
	uniqueRecs := make([]*Recommendation, 0, len(recs))
	for _, rec := range recs {
		if !seen[rec.Title] {
			seen[rec.Title] = true
			uniqueRecs = append(uniqueRecs, rec)
		}
	}

	return uniqueRecs
}
