class TopologyViewer {
    constructor(containerId) {
        this.containerId = containerId;
        this.cy = null;
        this.currentLayout = 'cose';
        this.pollingInterval = null;
        this.selectedService = null;
        this.init();
        this.loadTopology();
        this.startPolling();
        this.bindEvents();
    }

    init() {
        this.cy = cytoscape({
            container: document.getElementById(this.containerId),
            style: [
                {
                    selector: 'node',
                    style: {
                        'background-color': '#10b981',
                        'label': 'data(name)',
                        'color': '#e2e8f0',
                        'font-size': '12px',
                        'text-outline-width': 2,
                        'text-outline-color': '#0a0e17',
                        'text-valign': 'center',
                        'text-halign': 'center',
                        'width': '60px',
                        'height': '60px',
                        'border-width': 3,
                        'border-color': '#1f2937',
                        'transition-property': 'background-color, border-color, width, height',
                        'transition-duration': '0.3s',
                    }
                },
                {
                    selector: 'node[health_status = "healthy"]',
                    style: {
                        'background-color': '#10b981',
                        'border-color': '#059669',
                    }
                },
                {
                    selector: 'node[health_status = "degraded"]',
                    style: {
                        'background-color': '#f59e0b',
                        'border-color': '#d97706',
                    }
                },
                {
                    selector: 'node[health_status = "unhealthy"]',
                    style: {
                        'background-color': '#ef4444',
                        'border-color': '#dc2626',
                    }
                },
                {
                    selector: 'node[is_root_cause = "true"]',
                    style: {
                        'background-color': '#ef4444',
                        'border-color': '#fbbf24',
                        'border-width': 4,
                    }
                },
                {
                    selector: 'node:selected',
                    style: {
                        'border-color': '#00d4ff',
                        'border-width': 4,
                    }
                },
                {
                    selector: 'edge',
                    style: {
                        'width': 2,
                        'line-color': '#4b5563',
                        'target-arrow-color': '#4b5563',
                        'target-arrow-shape': 'triangle',
                        'arrow-scale': 1.5,
                        'curve-style': 'bezier',
                        'label': 'data(qps_label)',
                        'font-size': '10px',
                        'color': '#94a3b8',
                        'text-outline-width': 2,
                        'text-outline-color': '#0a0e17',
                        'text-rotation': 'autorotate',
                        'transition-property': 'line-color, width, target-arrow-color',
                        'transition-duration': '0.3s',
                    }
                },
                {
                    selector: 'edge[error_high = "true"]',
                    style: {
                        'line-color': '#ef4444',
                        'target-arrow-color': '#ef4444',
                        'width': 4,
                    }
                },
                {
                    selector: 'edge[error_medium = "true"]',
                    style: {
                        'line-color': '#f59e0b',
                        'target-arrow-color': '#f59e0b',
                        'width': 3,
                    }
                },
                {
                    selector: 'edge[error_low = "true"]',
                    style: {
                        'line-color': '#10b981',
                        'target-arrow-color': '#10b981',
                        'width': 2,
                    }
                },
                {
                    selector: 'edge:selected',
                    style: {
                        'line-color': '#00d4ff',
                        'target-arrow-color': '#00d4ff',
                        'width': 3,
                    }
                }
            ],
            wheelSensitivity: 0.2,
            minZoom: 0.2,
            maxZoom: 5,
        });

        this.cy.on('tap', 'node', (evt) => {
            const node = evt.target;
            const serviceName = node.data('name');
            this.selectedService = serviceName;
            if (window.serviceDetail) {
                window.serviceDetail.show(serviceName);
                document.getElementById('serviceDetailPanel').classList.add('open');
            }
        });

        this.cy.on('tap', (evt) => {
            if (evt.target === this.cy) {
                this.selectedService = null;
            }
        });
    }

    loadTopology() {
        fetch('/api/topology')
            .then(r => r.json())
            .then(data => {
                this.renderTopology(data);
                this.updateStats(data);
            })
            .catch(err => {
                console.error('Failed to load topology:', err);
            });
    }

    renderTopology(data) {
        const elements = [];

        data.nodes.forEach(node => {
            elements.push({
                data: {
                    id: node.id,
                    name: node.name,
                    health_status: node.health_status,
                    instance_count: node.instance_count,
                    metrics: node.metrics,
                    is_root_cause: node.is_root_cause || false,
                }
            });
        });

        data.edges.forEach(edge => {
            let errorLevel = 'low';
            if (edge.error_rate > 0.1) {
                errorLevel = 'high';
            } else if (edge.error_rate > 0.05) {
                errorLevel = 'medium';
            }

            elements.push({
                data: {
                    id: edge.id,
                    source: edge.source,
                    target: edge.target,
                    qps: edge.qps,
                    error_rate: edge.error_rate,
                    latency: edge.latency,
                    qps_label: `${Math.round(edge.qps)} QPS`,
                    error_high: errorLevel === 'high',
                    error_medium: errorLevel === 'medium',
                    error_low: errorLevel === 'low',
                }
            });
        });

        this.cy.elements().remove();
        this.cy.add(elements);
        this.runLayout();
    }

    runLayout() {
        let layoutOptions;
        
        switch(this.currentLayout) {
            case 'cose':
                layoutOptions = {
                    name: 'cose',
                    animate: true,
                    animationDuration: 500,
                    nodeDimensionsIncludeLabels: true,
                    refresh: 20,
                    fit: true,
                    padding: 50,
                    componentSpacing: 100,
                    nodeRepulsion: function(node) { return 400000; },
                    nodeOverlap: 20,
                    idealEdgeLength: function(edge) { return 100; },
                    edgeElasticity: function(edge) { return 0.01; },
                    nestingFactor: 5,
                    gravity: 80,
                    numIter: 1000,
                    initialTemp: 200,
                    coolingFactor: 0.95,
                    minTemp: 1.0,
                };
                break;
            
            case 'dagre':
                layoutOptions = {
                    name: 'dagre',
                    animate: true,
                    animationDuration: 500,
                    fit: true,
                    padding: 50,
                    nodeDimensionsIncludeLabels: true,
                    rankDir: 'LR',
                    rankSep: 100,
                    nodeSep: 50,
                };
                break;
            
            case 'circle':
                layoutOptions = {
                    name: 'circle',
                    animate: true,
                    animationDuration: 500,
                    fit: true,
                    padding: 50,
                    nodeDimensionsIncludeLabels: true,
                    spacingFactor: 1.5,
                };
                break;
            
            case 'grid':
                layoutOptions = {
                    name: 'grid',
                    animate: true,
                    animationDuration: 500,
                    fit: true,
                    padding: 50,
                    nodeDimensionsIncludeLabels: true,
                    spacingFactor: 1.5,
                };
                break;
            
            default:
                layoutOptions = { name: 'cose' };
        }

        this.cy.layout(layoutOptions).run();
    }

    setLayout(layoutName) {
        this.currentLayout = layoutName;
        this.runLayout();
    }

    updateStats(data) {
        const serviceCount = data.nodes.length;
        const edgeCount = data.edges.length;
        let totalQPS = 0;
        
        data.nodes.forEach(node => {
            if (node.metrics && node.metrics.qps) {
                totalQPS += node.metrics.qps;
            }
        });

        document.getElementById('serviceCount').textContent = serviceCount;
        document.getElementById('edgeCount').textContent = edgeCount;
        document.getElementById('totalQPS').textContent = Math.round(totalQPS).toLocaleString();
    }

    startPolling() {
        this.pollingInterval = setInterval(() => {
            this.loadTopology();
        }, 10000);
    }

    stopPolling() {
        if (this.pollingInterval) {
            clearInterval(this.pollingInterval);
            this.pollingInterval = null;
        }
    }

    bindEvents() {
        document.querySelectorAll('.layout-btn').forEach(btn => {
            btn.addEventListener('click', () => {
                document.querySelectorAll('.layout-btn').forEach(b => b.classList.remove('active'));
                btn.classList.add('active');
                this.setLayout(btn.dataset.layout);
            });
        });

        document.getElementById('zoomIn').addEventListener('click', () => {
            this.cy.zoom({ level: this.cy.zoom() * 1.2, renderedPosition: { x: this.cy.width() / 2, y: this.cy.height() / 2 } });
        });

        document.getElementById('zoomOut').addEventListener('click', () => {
            this.cy.zoom({ level: this.cy.zoom() * 0.8, renderedPosition: { x: this.cy.width() / 2, y: this.cy.height() / 2 } });
        });

        document.getElementById('zoomFit').addEventListener('click', () => {
            this.cy.fit(undefined, { padding: 50 });
        });
    }

    highlightRootCauses(services) {
        this.cy.elements('node').forEach(node => {
            node.data('is_root_cause', false);
        });

        services.forEach(serviceName => {
            const node = this.cy.getElementById(serviceName);
            if (node.length > 0) {
                node.data('is_root_cause', true);
                node.animate({
                    style: { 'border-color': '#fbbf24', 'border-width': 6 },
                    duration: 500,
                }, {
                    loop: true,
                    direction: 'alternating',
                });
            }
        });
    }

    clearRootCauseHighlight() {
        this.cy.elements('node').forEach(node => {
            node.data('is_root_cause', false);
        });
    }
}

document.addEventListener('DOMContentLoaded', () => {
    window.topology = new TopologyViewer('cy');
});
