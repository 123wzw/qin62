class ServiceDetail {
    constructor() {
        this.currentService = null;
        this.metricsChart = null;
        this.pollingInterval = null;
        this.bindEvents();
    }

    bindEvents() {
        document.getElementById('runRCABtn').addEventListener('click', () => {
            if (this.currentService) {
                this.runRCA(this.currentService);
            }
        });
    }

    show(serviceName) {
        this.currentService = serviceName;
        this.loadServiceDetail(serviceName);
        this.loadServiceMetrics(serviceName);
        this.loadRecentLogs(serviceName);
        this.startPolling();
    }

    hide() {
        this.stopPolling();
        this.currentService = null;
    }

    startPolling() {
        this.stopPolling();
        this.pollingInterval = setInterval(() => {
            if (this.currentService) {
                this.loadServiceMetrics(this.currentService);
            }
        }, 10000);
    }

    stopPolling() {
        if (this.pollingInterval) {
            clearInterval(this.pollingInterval);
            this.pollingInterval = null;
        }
    }

    loadServiceDetail(serviceName) {
        fetch(`/api/services/${encodeURIComponent(serviceName)}`)
            .then(r => r.json())
            .then(data => {
                this.renderServiceDetail(data);
            })
            .catch(err => {
                console.error('Failed to load service detail:', err);
            });
    }

    loadServiceMetrics(serviceName) {
        fetch(`/api/services/${encodeURIComponent(serviceName)}/metrics?range=1h`)
            .then(r => r.json())
            .then(data => {
                this.renderMetrics(data);
                this.renderMetricCards(data);
            })
            .catch(err => {
                console.error('Failed to load service metrics:', err);
            });
    }

    loadRecentLogs(serviceName) {
        fetch(`/api/logs?service=${encodeURIComponent(serviceName)}&limit=20`)
            .then(r => r.json())
            .then(data => {
                this.renderRecentLogs(data.logs);
            })
            .catch(err => {
                console.error('Failed to load recent logs:', err);
            });
    }

    renderServiceDetail(data) {
        document.getElementById('detailServiceName').textContent = data.name;
        document.getElementById('detailNamespace').textContent = data.namespace || 'default';
        document.getElementById('detailInstances').textContent = data.instance_count;
        
        const healthEl = document.getElementById('detailHealth');
        healthEl.textContent = data.health_status;
        healthEl.className = `detail-value health-${data.health_status}`;
        
        document.getElementById('detailVersion').textContent = (data.versions && data.versions.length > 0) 
            ? data.versions.join(', ') : '-';

        this.renderDependencies('upstreamList', data.upstream || []);
        this.renderDependencies('downstreamList', data.downstream || []);
    }

    renderDependencies(listId, dependencies) {
        const list = document.getElementById(listId);
        list.innerHTML = '';

        if (!dependencies || dependencies.length === 0) {
            list.innerHTML = '<li class="empty">暂无数据</li>';
            return;
        }

        dependencies.forEach(dep => {
            const li = document.createElement('li');
            let metricsText = '';
            if (dep.metrics) {
                metricsText = `${Math.round(dep.metrics.qps)} QPS, ${(dep.metrics.error_rate * 100).toFixed(2)}%`;
            }
            li.innerHTML = `
                <span>${dep.service_name}</span>
                <span class="dep-metrics">${metricsText}</span>
            `;
            li.style.cursor = 'pointer';
            li.addEventListener('click', () => {
                this.show(dep.service_name);
            });
            list.appendChild(li);
        });
    }

    renderMetricCards(data) {
        const qps = data.qps && data.qps.length > 0 ? data.qps[data.qps.length - 1] : 0;
        const errorRate = data.error_rate && data.error_rate.length > 0 ? data.error_rate[data.error_rate.length - 1] : 0;
        const latency = data.latency_p95 && data.latency_p95.length > 0 ? data.latency_p95[data.latency_p95.length - 1] : 0;

        document.getElementById('metricQPS').textContent = Math.round(qps);
        document.getElementById('metricErrorRate').textContent = (errorRate * 100).toFixed(2) + '%';
        document.getElementById('metricLatency').textContent = (latency * 1000).toFixed(1) + 'ms';
    }

    renderMetrics(data) {
        const ctx = document.getElementById('metricsChart').getContext('2d');

        if (this.metricsChart) {
            this.metricsChart.destroy();
        }

        const labels = data.timestamps.map(ts => {
            const d = new Date(ts);
            return d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
        });

        this.metricsChart = new Chart(ctx, {
            type: 'line',
            data: {
                labels: labels,
                datasets: [
                    {
                        label: 'QPS',
                        data: data.qps,
                        borderColor: '#00d4ff',
                        backgroundColor: 'rgba(0, 212, 255, 0.1)',
                        tension: 0.4,
                        fill: false,
                        yAxisID: 'y',
                    },
                    {
                        label: '错误率 (%)',
                        data: data.error_rate.map(v => v * 100),
                        borderColor: '#ef4444',
                        backgroundColor: 'rgba(239, 68, 68, 0.1)',
                        tension: 0.4,
                        fill: false,
                        yAxisID: 'y1',
                    },
                    {
                        label: 'P95 延迟 (ms)',
                        data: data.latency_p95.map(v => v * 1000),
                        borderColor: '#f59e0b',
                        backgroundColor: 'rgba(245, 158, 11, 0.1)',
                        tension: 0.4,
                        fill: false,
                        yAxisID: 'y2',
                    }
                ]
            },
            options: {
                responsive: true,
                maintainAspectRatio: false,
                interaction: {
                    mode: 'index',
                    intersect: false,
                },
                plugins: {
                    legend: {
                        display: true,
                        position: 'top',
                        labels: {
                            color: '#94a3b8',
                            font: {
                                size: 10,
                            },
                            boxWidth: 12,
                        }
                    },
                    tooltip: {
                        backgroundColor: '#1a2332',
                        titleColor: '#e2e8f0',
                        bodyColor: '#94a3b8',
                        borderColor: '#2d3748',
                        borderWidth: 1,
                    }
                },
                scales: {
                    x: {
                        grid: {
                            color: 'rgba(255, 255, 255, 0.05)',
                        },
                        ticks: {
                            color: '#64748b',
                            font: {
                                size: 10,
                            },
                            maxRotation: 0,
                        }
                    },
                    y: {
                        type: 'linear',
                        display: true,
                        position: 'left',
                        grid: {
                            color: 'rgba(255, 255, 255, 0.05)',
                        },
                        ticks: {
                            color: '#64748b',
                            font: {
                                size: 10,
                            },
                        },
                        title: {
                            display: false,
                        }
                    },
                    y1: {
                        type: 'linear',
                        display: false,
                        position: 'right',
                        grid: {
                            drawOnChartArea: false,
                        },
                    },
                    y2: {
                        type: 'linear',
                        display: false,
                        position: 'right',
                        grid: {
                            drawOnChartArea: false,
                        },
                    },
                }
            }
        });
    }

    renderRecentLogs(logs) {
        const container = document.getElementById('recentLogs');
        container.innerHTML = '';

        if (!logs || logs.length === 0) {
            container.innerHTML = '<div class="log-empty">暂无日志数据</div>';
            return;
        }

        logs.slice(0, 10).forEach(log => {
            const div = document.createElement('div');
            div.className = 'recent-log';
            const time = new Date(log.timestamp).toLocaleTimeString();
            div.textContent = `[${time}] [${log.level.toUpperCase()}] ${log.message.substring(0, 80)}...`;
            container.appendChild(div);
        });
    }

    runRCA(serviceName) {
        const resultDiv = document.getElementById('rcaResult');
        resultDiv.style.display = 'block';
        resultDiv.innerHTML = '<div class="rca-summary">分析中...</div>';

        fetch(`/api/topology/rca?service=${encodeURIComponent(serviceName)}`)
            .then(r => r.json())
            .then(data => {
                this.renderRCAResult(data);
                
                if (data.root_causes && window.topology) {
                    const rootCauseNames = data.root_causes.map(rc => rc.service);
                    window.topology.highlightRootCauses(rootCauseNames);
                }
            })
            .catch(err => {
                console.error('Failed to run RCA:', err);
                resultDiv.innerHTML = '<div class="rca-summary">分析失败</div>';
            });
    }

    renderRCAResult(data) {
        const resultDiv = document.getElementById('rcaResult');
        let html = '';

        html += `<div class="rca-summary">${data.summary}</div>`;

        if (data.root_causes && data.root_causes.length > 0) {
            html += '<div style="margin-bottom: 12px; font-weight: 600; color: #ef4444; font-size: 13px;">根因节点</div>';
            data.root_causes.forEach(rc => {
                html += `
                    <div class="rca-item">
                        <div class="rca-service">
                            <span>${rc.service}</span>
                            <span class="rca-confidence">${(rc.confidence * 100).toFixed(0)}%</span>
                        </div>
                        <div class="rca-reason">${rc.reason}</div>
                    </div>
                `;
            });
        }

        if (data.suspects && data.suspects.length > 0) {
            html += '<div style="margin: 12px 0; font-weight: 600; color: #f59e0b; font-size: 13px;">可疑节点</div>';
            data.suspects.forEach(s => {
                html += `
                    <div class="rca-item suspect">
                        <div class="rca-service">
                            <span>${s.service}</span>
                            <span class="rca-confidence">${(s.confidence * 100).toFixed(0)}%</span>
                        </div>
                        <div class="rca-reason">${s.reason}</div>
                    </div>
                `;
            });
        }

        resultDiv.innerHTML = html;
    }
}

document.addEventListener('DOMContentLoaded', () => {
    window.serviceDetail = new ServiceDetail();
});
