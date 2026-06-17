package xds

import (
	"context"
	"fmt"
	"sync"

	"github.com/lightmesh/lightmesh/pkg/common/types"
	"github.com/lightmesh/lightmesh/pkg/xds/cache"

	listenerv3 "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	discoveryv3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	"github.com/sirupsen/logrus"
)

type LDS struct {
	cache  *cache.SnapshotCache
	mu     sync.RWMutex
	logger *logrus.Entry
}

func NewLDS(cache *cache.SnapshotCache, logger *logrus.Logger) *LDS {
	return &LDS{
		cache:  cache,
		logger: logger.WithField("module", "lds"),
	}
}

func (l *LDS) StreamListeners(stream discoveryv3.AggregatedDiscoveryService_DeltaAggregatedResourcesServer) error {
	l.logger.Info("New LDS stream connection")
	return nil
}

func (l *LDS) GenerateListeners(node string, services []types.Service, trafficRoutes []types.TrafficRoute) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.logger.Infof("Generating listeners for node: %s, services: %d, routes: %d", node, len(services), len(trafficRoutes))

	routeMap := make(map[string]types.TrafficRoute)
	for _, tr := range trafficRoutes {
		routeMap[fmt.Sprintf("%s.%s", tr.Namespace, tr.Name)] = tr
	}

	var listeners []*listenerv3.Listener
	for _, svc := range services {
		routeConfigName := fmt.Sprintf("%s.%s", svc.Namespace, svc.Name)
		for _, port := range svc.Ports {
			listener, err := BuildListener(port, routeConfigName, port.Protocol)
			if err != nil {
				l.logger.Errorf("Failed to build listener for port %d: %v", port.Port, err)
				return err
			}
			listeners = append(listeners, listener)
			l.logger.Debugf("Built listener: %s for port %d", listener.Name, port.Port)
		}
	}

	if err := l.cache.SetListeners(node, listeners); err != nil {
		l.logger.Errorf("Failed to set listeners in cache: %v", err)
		return err
	}

	l.logger.Infof("Successfully generated %d listeners for node %s", len(listeners), node)
	return nil
}

func (l *LDS) GetListeners(ctx context.Context, node string) ([]*listenerv3.Listener, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()

	return l.cache.GetListeners(node)
}

func (l *LDS) RemoveListeners(node string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.logger.Infof("Removing listeners for node: %s", node)
	return l.cache.RemoveListeners(node)
}

func (l *LDS) TypeURL() string {
	return "type.googleapis.com/envoy.config.listener.v3.Listener"
}
